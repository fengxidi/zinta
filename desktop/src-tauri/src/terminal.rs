use std::collections::HashMap;
use std::env;
use std::fs;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::mpsc::{self, RecvTimeoutError};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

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
    writer: Mutex<Box<dyn Write + Send>>,
    killer: Mutex<Box<dyn portable_pty::ChildKiller + Send + Sync>>,
}

impl TerminalSession {
    fn write(&self, data: &str) -> Result<(), String> {
        let mut writer = self
            .writer
            .lock()
            .map_err(|_| "终端输入通道状态已损坏".to_string())?;
        writer
            .write_all(data.as_bytes())
            .and_then(|_| writer.flush())
            .map_err(|error| format!("写入终端失败: {error}"))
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
        let mut killer = self
            .killer
            .lock()
            .map_err(|_| "终端进程控制状态已损坏".to_string())?;
        killer
            .kill()
            .map_err(|error| format!("终止终端进程失败: {error}"))
    }
}

#[derive(Clone, Default)]
pub struct TerminalManager {
    sessions: Arc<Mutex<HashMap<String, Arc<TerminalSession>>>>,
    next_id: Arc<AtomicU64>,
}

impl TerminalManager {
    fn insert(&self, id: String, session: Arc<TerminalSession>) {
        self.sessions
            .lock()
            .expect("terminal state poisoned")
            .insert(id, session);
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
        if let Ok(comspec) = env::var("COMSPEC") {
            let path = PathBuf::from(comspec.trim());
            if path.is_file() {
                return (path.to_string_lossy().into_owned(), Vec::new());
            }
        }
        return ("cmd.exe".to_string(), Vec::new());
    }

    #[cfg(not(windows))]
    {
        let shell = env::var("SHELL")
            .ok()
            .map(|value| value.trim().to_string())
            .filter(|value| {
                value.starts_with('/')
                    && value.chars().all(|character| {
                        character.is_ascii_alphanumeric()
                            || matches!(character, '/' | '.' | '_' | '-')
                    })
                    && Path::new(value).is_file()
            })
            .unwrap_or_else(|| "/bin/bash".to_string());
        // Use an interactive (non-login) shell. Login profiles can run slow
        // desktop/toolchain hooks before the first prompt and make the terminal
        // appear stuck. Interactive shell rc files are still loaded.
        (shell, vec!["-i".to_string()])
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

fn emit_output(output: &Channel<TerminalOutputEvent>, id: &str, bytes: &[u8]) {
    if bytes.is_empty() {
        return;
    }
    let _ = output.send(TerminalOutputEvent {
        id: id.to_string(),
        data: STANDARD.encode(bytes),
    });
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
        let (sender, receiver) = mpsc::channel::<Vec<u8>>();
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
                    Err(error) => return Err(error),
                }
            }
        });

        let mut disconnected = false;
        while !disconnected {
            let mut batch = match receiver.recv() {
                Ok(bytes) => bytes,
                Err(_) => break,
            };
            let deadline = Instant::now() + OUTPUT_BATCH_WINDOW;
            while batch.len() < MAX_OUTPUT_BATCH {
                let remaining = deadline.saturating_duration_since(Instant::now());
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
            emit_output(&output, &id, &batch);
        }

        let read_result = reader_thread.join().unwrap_or_else(|_| {
            Err(std::io::Error::new(
                std::io::ErrorKind::Other,
                "终端输出线程异常退出",
            ))
        });

        if let Err(error) = &read_result {
            let _ = session.kill();
            let _ = child.wait();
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

        match child.wait() {
            Ok(status) => {
                manager.remove(&id);
                emit_exit(
                    &exit,
                    TerminalExitEvent {
                        id,
                        exit_code: Some(status.exit_code()),
                        signal: status.signal().map(str::to_string),
                        error: None,
                    },
                );
            }
            Err(error) => {
                manager.remove(&id);
                emit_exit(
                    &exit,
                    TerminalExitEvent {
                        id,
                        exit_code: None,
                        signal: None,
                        error: Some(format!("等待终端进程退出失败: {error}")),
                    },
                );
            }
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

    let mut child = slave
        .spawn_command(command)
        .map_err(|error| format!("启动终端 shell 失败（{shell}）: {error}"))?;
    let killer = child.clone_killer();
    let reader = match master.try_clone_reader() {
        Ok(reader) => reader,
        Err(error) => {
            let _ = child.kill();
            let _ = child.wait();
            return Err(format!("创建终端读取通道失败: {error}"));
        }
    };
    let writer = match master.take_writer() {
        Ok(writer) => writer,
        Err(error) => {
            let _ = child.kill();
            let _ = child.wait();
            return Err(format!("创建终端写入通道失败: {error}"));
        }
    };
    drop(slave);

    let id = format!(
        "term-{}-{}",
        std::process::id(),
        manager.next_id.fetch_add(1, Ordering::Relaxed)
    );
    let session = Arc::new(TerminalSession {
        master: Mutex::new(master),
        writer: Mutex::new(writer),
        killer: Mutex::new(killer),
    });
    manager.insert(id.clone(), Arc::clone(&session));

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
}
