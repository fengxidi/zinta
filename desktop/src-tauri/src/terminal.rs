use std::collections::HashMap;
use std::env;
use std::fs;
#[cfg(not(unix))]
use std::io::Write;
use std::io::{ErrorKind, Read};
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::mpsc::{self, RecvTimeoutError};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

#[cfg(unix)]
use std::os::unix::fs::PermissionsExt;

use base64::engine::general_purpose::STANDARD;
use base64::Engine;
use portable_pty::{native_pty_system, Child, CommandBuilder, MasterPty, PtyPair, PtySize};
use serde::{Deserialize, Serialize};
use tauri::ipc::Channel;

const DEFAULT_COLS: u16 = 120;
const DEFAULT_ROWS: u16 = 36;
const MAX_COLS: u16 = 1000;
const MAX_ROWS: u16 = 1000;
const READ_BUFFER_SIZE: usize = 16 * 1024;
const MAX_OUTPUT_BATCH: usize = 64 * 1024;
const OUTPUT_BATCH_WINDOW: Duration = Duration::from_millis(8);
const OUTPUT_QUEUE_CHUNKS: usize = 32;
const CHILD_POLL_INTERVAL: Duration = Duration::from_millis(100);
const OUTPUT_DRAIN_WINDOW: Duration = Duration::from_millis(100);
const OUTPUT_DRAIN_MAX: Duration = Duration::from_secs(1);
const MAX_INPUT_BYTES: usize = 64 * 1024;
#[cfg(unix)]
const INPUT_WRITE_CHUNK: usize = 1024;
#[cfg(unix)]
const INPUT_WRITE_TIMEOUT: Duration = Duration::from_secs(2);
#[cfg(unix)]
const PROCESS_KILL_GRACE: Duration = Duration::from_millis(500);

async fn blocking<T, F>(operation: F) -> Result<T, String>
where
    T: Send + 'static,
    F: FnOnce() -> Result<T, String> + Send + 'static,
{
    tauri::async_runtime::spawn_blocking(operation)
        .await
        .map_err(|error| format!("终端后台任务执行失败: {error}"))?
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct TerminalStartResult {
    pub id: String,
    pub shell: String,
    pub cwd: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct TerminalOutputEvent {
    id: String,
    data: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct TerminalExitEvent {
    id: String,
    exit_code: Option<u32>,
    signal: Option<String>,
    error: Option<String>,
}

struct TerminalSession {
    master: Mutex<Box<dyn MasterPty + Send>>,
    #[cfg(not(unix))]
    writer: Mutex<Box<dyn Write + Send>>,
    killer: Mutex<Box<dyn portable_pty::ChildKiller + Send + Sync>>,
    pid: Option<u32>,
    killed: AtomicBool,
}

impl TerminalSession {
    fn write(&self, data: &str) -> Result<(), String> {
        validate_input(data)?;

        #[cfg(unix)]
        {
            return self.write_unix(data.as_bytes());
        }

        #[cfg(not(unix))]
        {
            return self.write_blocking(data.as_bytes());
        }
    }

    #[cfg(not(unix))]
    fn write_blocking(&self, data: &[u8]) -> Result<(), String> {
        let mut writer = self
            .writer
            .lock()
            .map_err(|_| "终端输入通道状态已损坏".to_string())?;
        writer
            .write_all(data)
            .and_then(|_| writer.flush())
            .map_err(|error| format!("写入终端失败: {error}"))
    }

    #[cfg(unix)]
    fn write_unix(&self, mut data: &[u8]) -> Result<(), String> {
        let fd = {
            let master = self
                .master
                .lock()
                .map_err(|_| "终端尺寸控制状态已损坏".to_string())?;
            master
                .as_raw_fd()
                .ok_or_else(|| "终端输入通道不可用".to_string())?
        };
        let deadline = Instant::now() + INPUT_WRITE_TIMEOUT;

        while !data.is_empty() {
            let remaining = deadline.saturating_duration_since(Instant::now());
            if remaining.is_zero() {
                return Err("终端输入阻塞，粘贴内容可能只写入了一部分".to_string());
            }
            let mut poll_fd = libc::pollfd {
                fd,
                events: libc::POLLOUT,
                revents: 0,
            };
            let ready = unsafe {
                libc::poll(
                    &mut poll_fd,
                    1,
                    remaining.as_millis().min(i32::MAX as u128) as i32,
                )
            };
            if ready < 0 {
                let error = std::io::Error::last_os_error();
                if error.kind() == ErrorKind::Interrupted {
                    continue;
                }
                return Err(format!("等待终端输入通道失败: {error}"));
            }
            if ready == 0 {
                return Err("终端输入阻塞，粘贴内容可能只写入了一部分".to_string());
            }
            if poll_fd.revents & (libc::POLLERR | libc::POLLHUP | libc::POLLNVAL) != 0 {
                return Err("终端输入通道已关闭".to_string());
            }

            let chunk = data.len().min(INPUT_WRITE_CHUNK);
            let written = unsafe { libc::write(fd, data.as_ptr().cast(), chunk) };
            if written > 0 {
                data = &data[written as usize..];
                continue;
            }
            let error = std::io::Error::last_os_error();
            if matches!(error.kind(), ErrorKind::Interrupted | ErrorKind::WouldBlock) {
                continue;
            }
            return Err(format!("写入终端失败: {error}"));
        }
        Ok(())
    }

    fn resize(&self, cols: u16, rows: u16) -> Result<(), String> {
        let size = pty_size(cols, rows)?;
        let master = self
            .master
            .lock()
            .map_err(|_| "终端尺寸控制状态已损坏".to_string())?;
        master
            .resize(size)
            .map_err(|error| format!("调整终端尺寸失败: {error}"))
    }

    fn kill(&self) -> Result<(), String> {
        if self.killed.swap(true, Ordering::AcqRel) {
            return Ok(());
        }

        #[cfg(unix)]
        {
            let groups = self.process_groups();
            if groups.is_empty() {
                let result = self
                    .killer
                    .lock()
                    .map_err(|_| "终端进程控制状态已损坏".to_string())
                    .and_then(|mut killer| {
                        killer
                            .kill()
                            .map_err(|error| format!("终止终端进程失败: {error}"))
                    });
                if result.is_err() {
                    self.killed.store(false, Ordering::Release);
                }
                return result;
            }
            for group in &groups {
                unsafe {
                    libc::kill(-(*group as i32), libc::SIGHUP);
                }
            }
            thread::spawn(move || {
                thread::sleep(PROCESS_KILL_GRACE);
                for group in groups {
                    let group = -(group as i32);
                    if unsafe { libc::kill(group, 0) } == 0 {
                        unsafe {
                            libc::kill(group, libc::SIGKILL);
                        }
                    }
                }
            });
            return Ok(());
        }

        #[cfg(not(unix))]
        {
            let result = self
                .killer
                .lock()
                .map_err(|_| "终端进程控制状态已损坏".to_string())
                .and_then(|mut killer| {
                    killer
                        .kill()
                        .map_err(|error| format!("终止终端进程失败: {error}"))
                });
            if result.is_err() {
                self.killed.store(false, Ordering::Release);
            }
            result
        }
    }

    #[cfg(unix)]
    fn process_groups(&self) -> Vec<u32> {
        let mut groups = Vec::with_capacity(2);
        if let Some(pid) = self.pid.filter(|pid| *pid > 0) {
            groups.push(pid);
        }
        if let Ok(master) = self.master.lock() {
            if let Some(leader) = master.process_group_leader() {
                let leader = leader as u32;
                if leader > 0 && !groups.contains(&leader) {
                    groups.push(leader);
                }
            }
        }
        groups
    }
}

fn validate_input(data: &str) -> Result<(), String> {
    if data.len() > MAX_INPUT_BYTES {
        return Err(format!(
            "单次终端输入不能超过 {} KB",
            MAX_INPUT_BYTES / 1024
        ));
    }
    Ok(())
}

#[derive(Clone, Default)]
pub struct TerminalManager {
    sessions: Arc<Mutex<HashMap<String, Arc<TerminalSession>>>>,
    next_id: Arc<AtomicU64>,
}

impl TerminalManager {
    fn insert(&self, id: String, session: Arc<TerminalSession>) -> Result<(), String> {
        self.sessions
            .lock()
            .map_err(|_| "终端会话表状态已损坏".to_string())?
            .insert(id, session);
        Ok(())
    }

    fn get(&self, id: &str) -> Result<Arc<TerminalSession>, String> {
        self.sessions
            .lock()
            .map_err(|_| "终端会话表状态已损坏".to_string())?
            .get(id)
            .cloned()
            .ok_or_else(|| "终端会话不存在或已关闭".to_string())
    }

    fn remove(&self, id: &str) -> Option<Arc<TerminalSession>> {
        self.sessions
            .lock()
            .ok()
            .and_then(|mut sessions| sessions.remove(id))
    }

    pub fn stop_all(&self) {
        let sessions = self
            .sessions
            .lock()
            .map(|mut sessions| std::mem::take(&mut *sessions))
            .unwrap_or_default();
        for session in sessions.into_values() {
            let _ = session.kill();
        }
    }
}

fn pty_size(cols: u16, rows: u16) -> Result<PtySize, String> {
    if cols == 0 || rows == 0 || cols > MAX_COLS || rows > MAX_ROWS {
        return Err(format!(
            "终端尺寸不合法: {cols}×{rows}，允许范围为 1–{MAX_COLS} 列、1–{MAX_ROWS} 行"
        ));
    }
    Ok(PtySize {
        cols,
        rows,
        pixel_width: 0,
        pixel_height: 0,
    })
}

fn resolve_shell() -> (String, Vec<String>) {
    #[cfg(windows)]
    {
        if let Some(path) = env::var_os("SHELL")
            .map(PathBuf::from)
            .filter(|path| path.is_file())
        {
            let stem = path
                .file_stem()
                .and_then(|value| value.to_str())
                .unwrap_or_default()
                .to_ascii_lowercase();
            let args = if matches!(stem.as_str(), "bash" | "zsh" | "sh") {
                vec!["--login".to_string(), "-i".to_string()]
            } else {
                Vec::new()
            };
            return (path.to_string_lossy().into_owned(), args);
        }
        for name in ["pwsh", "powershell"] {
            let candidates = [name.to_string(), format!("{name}.exe")];
            if let Some(path) = env::var_os("PATH").and_then(|value| {
                env::split_paths(&value)
                    .flat_map(|directory| candidates.iter().map(move |name| directory.join(name)))
                    .find(|path| path.is_file())
            }) {
                return (
                    path.to_string_lossy().into_owned(),
                    vec!["-NoLogo".to_string()],
                );
            }
        }
        if let Some(comspec) = env::var_os("COMSPEC").map(PathBuf::from) {
            if comspec.is_file() {
                return (comspec.to_string_lossy().into_owned(), Vec::new());
            }
        }
        return ("cmd.exe".to_string(), Vec::new());
    }

    #[cfg(not(windows))]
    {
        let mut candidates = Vec::new();
        if let Some(value) = env::var_os("SHELL") {
            let path = PathBuf::from(value);
            if path.is_absolute() {
                candidates.push(path);
            }
        }
        candidates.extend(
            ["/bin/bash", "/bin/zsh", "/bin/sh"]
                .into_iter()
                .map(PathBuf::from),
        );
        let shell = candidates
            .into_iter()
            .find(|path| {
                fs::metadata(path)
                    .map(|metadata| {
                        metadata.is_file() && metadata.permissions().mode() & 0o111 != 0
                    })
                    .unwrap_or(false)
            })
            .unwrap_or_else(|| PathBuf::from("/bin/sh"));
        // Use an interactive (non-login) shell. Login profiles can run slow
        // desktop/toolchain hooks before the first prompt and make the terminal
        // appear stuck. Interactive shell rc files are still loaded.
        (shell.to_string_lossy().into_owned(), vec!["-i".to_string()])
    }
}

fn resolve_cwd(cwd: &str) -> Result<PathBuf, String> {
    if cwd.trim().is_empty() {
        return Err("终端工作目录不能为空".into());
    }
    let path = fs::canonicalize(cwd).map_err(|error| format!("无法访问终端目录 {cwd}: {error}"))?;
    if !path.is_dir() {
        return Err(format!("终端工作目录不是目录: {}", path.display()));
    }
    Ok(path)
}

fn emit_output(output: &Channel<TerminalOutputEvent>, id: &str, bytes: &[u8]) -> bool {
    if bytes.is_empty() {
        return true;
    }
    output
        .send(TerminalOutputEvent {
            id: id.to_string(),
            data: STANDARD.encode(bytes),
        })
        .is_ok()
}

fn emit_exit(output: &Channel<TerminalExitEvent>, event: TerminalExitEvent) {
    let _ = output.send(event);
}

fn pump_output<R: Read + Send + 'static>(
    output: Channel<TerminalOutputEvent>,
    exit: Channel<TerminalExitEvent>,
    manager: TerminalManager,
    id: String,
    session: Arc<TerminalSession>,
    mut child: Box<dyn Child + Send + Sync>,
    mut reader: R,
) {
    thread::spawn(move || {
        // The reader and emitter are decoupled by a bounded queue. If the UI or
        // IPC channel falls behind, the PTY reader waits instead of growing an
        // unbounded in-memory backlog.
        let (sender, receiver) = mpsc::sync_channel::<Vec<u8>>(OUTPUT_QUEUE_CHUNKS);
        let reader_thread = thread::spawn(move || -> std::io::Result<()> {
            let mut buffer = vec![0_u8; READ_BUFFER_SIZE];
            loop {
                match reader.read(&mut buffer) {
                    Ok(0) => return Ok(()),
                    Ok(size) => {
                        if sender.send(buffer[..size].to_vec()).is_err() {
                            return Ok(());
                        }
                    }
                    Err(error) if error.kind() == ErrorKind::Interrupted => continue,
                    Err(error) => return Err(error),
                }
            }
        });

        let mut exit_status: Option<std::io::Result<portable_pty::ExitStatus>> = None;
        let mut drain_deadline: Option<Instant> = None;
        let mut drain_hard_deadline: Option<Instant> = None;
        let mut next_child_poll = Instant::now() + CHILD_POLL_INTERVAL;
        let mut disconnected = false;
        let mut output_failed = false;

        loop {
            if exit_status.is_none() && Instant::now() >= next_child_poll {
                match child.try_wait() {
                    Ok(Some(status)) => {
                        let now = Instant::now();
                        exit_status = Some(Ok(status));
                        drain_deadline = Some(now + OUTPUT_DRAIN_WINDOW);
                        drain_hard_deadline = Some(now + OUTPUT_DRAIN_MAX);
                    }
                    Ok(None) => {
                        next_child_poll = Instant::now() + CHILD_POLL_INTERVAL;
                    }
                    Err(error) => {
                        exit_status = Some(Err(error));
                        drain_deadline = Some(Instant::now());
                    }
                }
            }

            if let Some(deadline) = drain_deadline {
                let deadline = drain_hard_deadline
                    .map(|hard| deadline.min(hard))
                    .unwrap_or(deadline);
                if Instant::now() >= deadline {
                    break;
                }
            }

            let next_check = drain_deadline.unwrap_or(next_child_poll);
            let wait = next_check.saturating_duration_since(Instant::now());
            match receiver.recv_timeout(wait) {
                Ok(bytes) => {
                    let mut batch = bytes;
                    let batch_deadline = Instant::now() + OUTPUT_BATCH_WINDOW;
                    while batch.len() < MAX_OUTPUT_BATCH {
                        let remaining = batch_deadline.saturating_duration_since(Instant::now());
                        if remaining.is_zero() {
                            break;
                        }
                        match receiver.recv_timeout(remaining) {
                            Ok(bytes) => batch.extend_from_slice(&bytes),
                            Err(RecvTimeoutError::Timeout) => break,
                            Err(RecvTimeoutError::Disconnected) => {
                                disconnected = true;
                                break;
                            }
                        }
                    }
                    if drain_deadline.is_some() {
                        if let Some(hard) = drain_hard_deadline {
                            drain_deadline = Some((Instant::now() + OUTPUT_DRAIN_WINDOW).min(hard));
                        }
                    }
                    if !emit_output(&output, &id, &batch) {
                        output_failed = true;
                        break;
                    }
                }
                Err(RecvTimeoutError::Timeout) => continue,
                Err(RecvTimeoutError::Disconnected) => {
                    disconnected = true;
                    break;
                }
            }
        }

        drop(receiver);

        if disconnected {
            let read_result = reader_thread.join().unwrap_or_else(|_| {
                Err(std::io::Error::new(
                    ErrorKind::Other,
                    "终端输出线程异常退出",
                ))
            });
            if let Err(error) = read_result {
                let _ = session.kill();
                let _ = if let Some(status) = exit_status {
                    status
                } else {
                    child.wait()
                };
                manager.remove(&id);
                emit_exit(
                    &exit,
                    TerminalExitEvent {
                        id,
                        exit_code: None,
                        signal: None,
                        error: Some(format!("读取终端输出失败: {error}")),
                    },
                );
                return;
            }
        } else if output_failed || !disconnected {
            // The UI went away before the shell exited, or a child kept the
            // PTY slave open after the shell terminated. Tear down the process
            // group instead of leaving an unreachable session behind.
            let _ = session.kill();
        }

        let status = match exit_status {
            Some(status) => status,
            None => child.wait(),
        };
        manager.remove(&id);
        match status {
            Ok(status) => emit_exit(
                &exit,
                TerminalExitEvent {
                    id,
                    exit_code: Some(status.exit_code()),
                    signal: status.signal().map(str::to_string),
                    error: None,
                },
            ),
            Err(error) => emit_exit(
                &exit,
                TerminalExitEvent {
                    id,
                    exit_code: None,
                    signal: None,
                    error: Some(format!("等待终端进程退出失败: {error}")),
                },
            ),
        }
    });
}

fn start_terminal_session(
    manager: &TerminalManager,
    cwd: String,
    cols: Option<u16>,
    rows: Option<u16>,
    on_output: Channel<TerminalOutputEvent>,
    on_exit: Channel<TerminalExitEvent>,
) -> Result<TerminalStartResult, String> {
    let cwd = resolve_cwd(&cwd)?;
    let cols = cols
        .filter(|value| *value > 0 && *value <= MAX_COLS)
        .unwrap_or(DEFAULT_COLS);
    let rows = rows
        .filter(|value| *value > 0 && *value <= MAX_ROWS)
        .unwrap_or(DEFAULT_ROWS);
    let size = pty_size(cols, rows)?;
    let (shell, shell_args) = resolve_shell();

    let pty_system = native_pty_system();
    let PtyPair { slave, master } = pty_system
        .openpty(size)
        .map_err(|error| format!("创建 PTY 失败: {error}"))?;

    let mut command = CommandBuilder::new(&shell);
    command.args(shell_args);
    command.cwd(&cwd);
    command.env("TERM", "xterm-256color");
    command.env("COLORTERM", "truecolor");
    command.env("TERM_PROGRAM", "Zinta");
    #[cfg(unix)]
    command.env("PWD", &cwd);
    #[cfg(windows)]
    command.env("CHERE_INVOKING", "1");

    let mut child = slave
        .spawn_command(command)
        .map_err(|error| format!("启动终端 shell 失败（{shell}）: {error}"))?;
    drop(slave);
    let killer = child.clone_killer();
    let pid = child.process_id();
    let reader = match master.try_clone_reader() {
        Ok(reader) => reader,
        Err(error) => {
            let _ = child.kill();
            let _ = child.wait();
            return Err(format!("创建终端读取通道失败: {error}"));
        }
    };
    #[cfg(not(unix))]
    let writer = match master.take_writer() {
        Ok(writer) => writer,
        Err(error) => {
            let _ = child.kill();
            let _ = child.wait();
            return Err(format!("创建终端写入通道失败: {error}"));
        }
    };

    let id = format!(
        "term-{}-{}",
        std::process::id(),
        manager.next_id.fetch_add(1, Ordering::Relaxed)
    );
    let session = Arc::new(TerminalSession {
        master: Mutex::new(master),
        #[cfg(not(unix))]
        writer: Mutex::new(writer),
        killer: Mutex::new(killer),
        pid,
        killed: AtomicBool::new(false),
    });
    if let Err(error) = manager.insert(id.clone(), Arc::clone(&session)) {
        let _ = session.kill();
        let _ = child.wait();
        return Err(error);
    }

    pump_output(
        on_output,
        on_exit,
        manager.clone(),
        id.clone(),
        session,
        child,
        reader,
    );

    Ok(TerminalStartResult {
        id,
        shell,
        cwd: cwd.to_string_lossy().into_owned(),
    })
}

#[tauri::command]
pub async fn terminal_start(
    manager: tauri::State<'_, TerminalManager>,
    cwd: String,
    cols: Option<u16>,
    rows: Option<u16>,
    on_output: Channel<TerminalOutputEvent>,
    on_exit: Channel<TerminalExitEvent>,
) -> Result<TerminalStartResult, String> {
    let manager = manager.inner().clone();
    blocking(move || start_terminal_session(&manager, cwd, cols, rows, on_output, on_exit)).await
}

#[tauri::command]
pub async fn terminal_write(
    manager: tauri::State<'_, TerminalManager>,
    id: String,
    data: String,
) -> Result<(), String> {
    let manager = manager.inner().clone();
    blocking(move || manager.get(&id)?.write(&data)).await
}

#[tauri::command]
pub async fn terminal_resize(
    manager: tauri::State<'_, TerminalManager>,
    id: String,
    cols: u16,
    rows: u16,
) -> Result<(), String> {
    let manager = manager.inner().clone();
    blocking(move || manager.get(&id)?.resize(cols, rows)).await
}

#[tauri::command]
pub async fn terminal_stop(
    manager: tauri::State<'_, TerminalManager>,
    id: String,
) -> Result<(), String> {
    let manager = manager.inner().clone();
    blocking(move || {
        let session = manager
            .remove(&id)
            .ok_or_else(|| "终端会话不存在或已关闭".to_string())?;
        session.kill()
    })
    .await
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn serializes_terminal_result_as_camel_case() {
        let value = serde_json::to_value(TerminalStartResult {
            id: "term-1".into(),
            shell: "/bin/bash".into(),
            cwd: "/tmp".into(),
        })
        .unwrap();
        assert_eq!(value["id"], "term-1");
        assert_eq!(value["shell"], "/bin/bash");
        assert_eq!(value["cwd"], "/tmp");
    }

    #[test]
    fn output_event_uses_base64_payload() {
        let value = serde_json::to_value(TerminalOutputEvent {
            id: "term-1".into(),
            data: STANDARD.encode(b"hello\r\n"),
        })
        .unwrap();
        assert_eq!(value["id"], "term-1");
        assert_eq!(value["data"], "aGVsbG8NCg==");
    }

    #[test]
    fn exit_event_serializes_status_fields() {
        let value = serde_json::to_value(TerminalExitEvent {
            id: "term-1".into(),
            exit_code: Some(7),
            signal: None,
            error: None,
        })
        .unwrap();
        assert_eq!(value["exitCode"], 7);
        assert!(value.get("signal").is_some());
    }

    #[test]
    fn rejects_invalid_terminal_sizes() {
        assert!(pty_size(0, 24).is_err());
        assert!(pty_size(80, 0).is_err());
        assert!(pty_size(MAX_COLS + 1, 24).is_err());
        assert_eq!(pty_size(80, 24).unwrap().cols, 80);
    }

    #[test]
    fn rejects_oversized_terminal_input() {
        assert!(validate_input(&"a".repeat(MAX_INPUT_BYTES)).is_ok());
        assert!(validate_input(&"a".repeat(MAX_INPUT_BYTES + 1)).is_err());
    }

    #[cfg(unix)]
    #[test]
    fn terminal_channel_streams_shell_output() {
        use std::sync::mpsc;
        use tauri::ipc::InvokeResponseBody;

        let previous_shell = std::env::var("SHELL").ok();
        std::env::set_var("SHELL", "/bin/sh");
        let manager = TerminalManager::default();
        let (sender, receiver) = mpsc::channel::<String>();
        let on_output = Channel::<TerminalOutputEvent>::new(move |body| {
            if let InvokeResponseBody::Json(json) = body {
                if let Ok(event) = serde_json::from_str::<TerminalOutputEvent>(&json) {
                    let _ = sender.send(event.data);
                }
            }
            Ok(())
        });
        let on_exit = Channel::<TerminalExitEvent>::new(|_| Ok(()));
        let result = start_terminal_session(
            &manager,
            "/tmp".into(),
            Some(80),
            Some(24),
            on_output,
            on_exit,
        )
        .unwrap();

        let deadline = Instant::now() + Duration::from_secs(3);
        let mut saw_output = false;
        while Instant::now() < deadline {
            if let Ok(encoded) = receiver.recv_timeout(Duration::from_millis(100)) {
                if !STANDARD.decode(encoded).unwrap_or_default().is_empty() {
                    saw_output = true;
                    break;
                }
            }
        }
        manager.stop_all();
        match previous_shell {
            Some(value) => std::env::set_var("SHELL", value),
            None => std::env::remove_var("SHELL"),
        }
        assert!(
            saw_output,
            "terminal channel did not receive shell output for {}",
            result.id
        );
    }

    #[cfg(unix)]
    #[test]
    fn native_pty_io_and_resize_work() {
        let pty_system = native_pty_system();
        let PtyPair { slave, master } = pty_system.openpty(pty_size(80, 24).unwrap()).unwrap();
        let mut command = CommandBuilder::new("/bin/sh");
        command.args(["-c", "printf pty-ok"]);

        let mut child = slave.spawn_command(command).unwrap();
        let mut reader = master.try_clone_reader().unwrap();
        let _writer = master.take_writer().unwrap();
        drop(slave);

        master.resize(pty_size(101, 31).unwrap()).unwrap();
        let resized = master.get_size().unwrap();
        assert_eq!((resized.cols, resized.rows), (101, 31));

        let mut output = Vec::new();
        reader.read_to_end(&mut output).unwrap();
        assert!(String::from_utf8_lossy(&output).contains("pty-ok"));
        assert!(child.wait().unwrap().success());
    }

    #[cfg(unix)]
    #[test]
    fn native_pty_write_preserves_utf8_input() {
        let pty_system = native_pty_system();
        let PtyPair { slave, master } = pty_system.openpty(pty_size(80, 24).unwrap()).unwrap();
        let command = CommandBuilder::new("/bin/sh");
        let mut child = slave.spawn_command(command).unwrap();
        let pid = child.process_id();
        let killer = child.clone_killer();
        let mut reader = master.try_clone_reader().unwrap();
        drop(slave);
        let session = TerminalSession {
            master: Mutex::new(master),
            killer: Mutex::new(killer),
            pid,
            killed: AtomicBool::new(false),
        };

        session
            .write("printf '终端-ok\\n'; exit\r")
            .expect("terminal input should be accepted");
        let mut output = Vec::new();
        reader.read_to_end(&mut output).unwrap();
        assert!(String::from_utf8_lossy(&output).contains("终端-ok"));
        assert!(child.wait().unwrap().success());
    }

    #[cfg(unix)]
    #[test]
    fn terminal_exit_is_reported_when_a_background_job_holds_the_pty() {
        use std::sync::mpsc;
        use tauri::ipc::InvokeResponseBody;

        let pty_system = native_pty_system();
        let PtyPair { slave, master } = pty_system.openpty(pty_size(80, 24).unwrap()).unwrap();
        let mut command = CommandBuilder::new("/bin/sh");
        command.args(["-c", "printf ready; sleep 30 & exit 7"]);

        let child = slave.spawn_command(command).unwrap();
        let pid = child.process_id();
        let killer = child.clone_killer();
        let reader = master.try_clone_reader().unwrap();
        drop(slave);
        let session = Arc::new(TerminalSession {
            master: Mutex::new(master),
            killer: Mutex::new(killer),
            pid,
            killed: AtomicBool::new(false),
        });
        let manager = TerminalManager::default();
        let id = "term-background".to_string();
        manager.insert(id.clone(), Arc::clone(&session)).unwrap();

        let (output_sender, output_receiver) = mpsc::channel::<String>();
        let on_output = Channel::<TerminalOutputEvent>::new(move |body| {
            if let InvokeResponseBody::Json(json) = body {
                if let Ok(event) = serde_json::from_str::<TerminalOutputEvent>(&json) {
                    let _ = output_sender.send(event.data);
                }
            }
            Ok(())
        });
        let (exit_sender, exit_receiver) = mpsc::channel::<TerminalExitEvent>();
        let on_exit = Channel::<TerminalExitEvent>::new(move |body| {
            if let InvokeResponseBody::Json(json) = body {
                if let Ok(event) = serde_json::from_str::<TerminalExitEvent>(&json) {
                    let _ = exit_sender.send(event);
                }
            }
            Ok(())
        });
        pump_output(
            on_output,
            on_exit,
            manager.clone(),
            id.clone(),
            session,
            child,
            reader,
        );

        let exit = exit_receiver
            .recv_timeout(Duration::from_secs(3))
            .expect("terminal did not report its exit");
        assert_eq!(exit.exit_code, Some(7));
        assert!(manager.get(&id).is_err());

        let mut output = Vec::new();
        while let Ok(encoded) = output_receiver.recv_timeout(Duration::from_millis(20)) {
            output.extend(STANDARD.decode(encoded).unwrap_or_default());
        }
        assert!(String::from_utf8_lossy(&output).contains("ready"));
    }

    #[cfg(unix)]
    #[test]
    fn stopping_terminal_terminates_the_process_group() {
        let pty_system = native_pty_system();
        let PtyPair { slave, master } = pty_system.openpty(pty_size(80, 24).unwrap()).unwrap();
        let mut command = CommandBuilder::new("/bin/sh");
        command.args(["-c", "trap '' HUP; sleep 30 & wait"]);

        let mut child = slave.spawn_command(command).unwrap();
        let pid = child.process_id().unwrap();
        let killer = child.clone_killer();
        drop(slave);
        let session = TerminalSession {
            master: Mutex::new(master),
            killer: Mutex::new(killer),
            pid: Some(pid),
            killed: AtomicBool::new(false),
        };

        let started = Instant::now();
        session.kill().unwrap();
        let _ = child.wait().unwrap();
        assert!(started.elapsed() < Duration::from_secs(2));
        let gone = unsafe { libc::kill(-(pid as i32), 0) };
        assert_eq!(gone, -1);
        assert_eq!(
            std::io::Error::last_os_error().raw_os_error(),
            Some(libc::ESRCH)
        );
    }
}
