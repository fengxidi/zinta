use std::collections::HashMap;
use std::env;
use std::fs;
use std::io::{Read, Write};
use std::path::PathBuf;
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::Duration;

use base64::engine::general_purpose::STANDARD;
use base64::Engine;
use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Emitter};

const TERMINAL_EVENT: &str = "terminal-output";

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct TerminalStartResult {
    pub id: String,
    pub shell: String,
    pub cwd: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
struct TerminalOutputEvent {
    id: String,
    data: String,
}

struct TerminalSession {
    child: Child,
    stdin: Option<ChildStdin>,
    cols: u16,
    rows: u16,
}

#[derive(Clone, Default)]
pub struct TerminalManager {
    sessions: Arc<Mutex<HashMap<String, TerminalSession>>>,
    next_id: Arc<AtomicU64>,
}

impl TerminalManager {
    fn insert(&self, id: String, session: TerminalSession) {
        self.sessions
            .lock()
            .expect("terminal state poisoned")
            .insert(id, session);
    }

    fn write(&self, id: &str, data: &str) -> Result<(), String> {
        let mut sessions = self.sessions.lock().expect("terminal state poisoned");
        let session = sessions
            .get_mut(id)
            .ok_or_else(|| "终端会话不存在或已关闭".to_string())?;
        let stdin = session
            .stdin
            .as_mut()
            .ok_or_else(|| "终端输入通道不可用".to_string())?;
        stdin
            .write_all(data.as_bytes())
            .and_then(|_| stdin.flush())
            .map_err(|e| format!("写入终端失败: {e}"))
    }

    fn resize(&self, id: &str, cols: u16, rows: u16) -> Result<(), String> {
        if cols == 0 || rows == 0 || cols > 1000 || rows > 1000 {
            return Err("终端尺寸不合法".into());
        }
        let mut sessions = self.sessions.lock().expect("terminal state poisoned");
        let session = sessions
            .get_mut(id)
            .ok_or_else(|| "终端会话不存在或已关闭".to_string())?;
        session.cols = cols;
        session.rows = rows;
        Ok(())
    }

    fn stop(&self, id: &str) -> Result<(), String> {
        let session = self
            .sessions
            .lock()
            .expect("terminal state poisoned")
            .remove(id)
            .ok_or_else(|| "终端会话不存在或已关闭".to_string())?;
        stop_session(session);
        Ok(())
    }

    pub fn stop_all(&self) {
        let sessions = {
            let mut guard = self.sessions.lock().expect("terminal state poisoned");
            std::mem::take(&mut *guard)
        };
        for session in sessions.into_values() {
            stop_session(session);
        }
    }
}

fn stop_session(mut session: TerminalSession) {
    drop(session.stdin.take());
    thread::sleep(Duration::from_millis(40));
    if session.child.try_wait().ok().flatten().is_none() {
        let _ = session.child.kill();
    }
    let _ = session.child.wait();
}

fn resolve_shell() -> String {
    if let Ok(shell) = env::var("SHELL") {
        let shell = shell.trim();
        if !shell.is_empty()
            && shell.starts_with('/')
            && shell
                .chars()
                .all(|c| c.is_ascii_alphanumeric() || matches!(c, '/' | '.' | '_' | '-'))
        {
            let path = PathBuf::from(shell);
            if path.is_file() {
                return shell.to_string();
            }
        }
    }
    "/bin/bash".into()
}

fn resolve_cwd(cwd: &str) -> Result<PathBuf, String> {
    if cwd.trim().is_empty() {
        return Err("终端工作目录不能为空".into());
    }
    let path = fs::canonicalize(cwd).map_err(|e| format!("无法访问终端目录 {cwd}: {e}"))?;
    if !path.is_dir() {
        return Err(format!("终端工作目录不是目录: {}", path.display()));
    }
    Ok(path)
}

fn emit_output(app: AppHandle, id: String, bytes: &[u8]) {
    if bytes.is_empty() {
        return;
    }
    let _ = app.emit(
        TERMINAL_EVENT,
        TerminalOutputEvent {
            id,
            data: STANDARD.encode(bytes),
        },
    );
}

fn pump_output<R: Read + Send + 'static>(app: AppHandle, id: String, mut reader: R) {
    thread::spawn(move || {
        let mut buffer = [0_u8; 4096];
        loop {
            match reader.read(&mut buffer) {
                Ok(0) => break,
                Ok(size) => emit_output(app.clone(), id.clone(), &buffer[..size]),
                Err(_) => break,
            }
        }
    });
}

#[tauri::command]
pub fn terminal_start(
    app: AppHandle,
    manager: tauri::State<'_, TerminalManager>,
    cwd: String,
) -> Result<TerminalStartResult, String> {
    let cwd = resolve_cwd(&cwd)?;
    let shell = resolve_shell();
    let command = format!("{shell} -il");
    let mut child = Command::new("script")
        .arg("-qfec")
        .arg(&command)
        .arg("/dev/null")
        .current_dir(&cwd)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| format!("启动 PTY 失败（需要 Linux script 命令）: {e}"))?;
    let stdin = child.stdin.take();
    let stdout = child
        .stdout
        .take()
        .ok_or_else(|| "PTY stdout 不可用".to_string())?;
    let stderr = child
        .stderr
        .take()
        .ok_or_else(|| "PTY stderr 不可用".to_string())?;

    let id = format!(
        "term-{}-{}",
        std::process::id(),
        manager.next_id.fetch_add(1, Ordering::Relaxed)
    );
    manager.insert(
        id.clone(),
        TerminalSession {
            child,
            stdin,
            cols: 100,
            rows: 30,
        },
    );
    pump_output(app.clone(), id.clone(), stdout);
    pump_output(app, id.clone(), stderr);

    Ok(TerminalStartResult {
        id,
        shell,
        cwd: cwd.to_string_lossy().into_owned(),
    })
}

#[tauri::command]
pub fn terminal_write(
    manager: tauri::State<'_, TerminalManager>,
    id: String,
    data: String,
) -> Result<(), String> {
    manager.write(&id, &data)
}

#[tauri::command]
pub fn terminal_resize(
    manager: tauri::State<'_, TerminalManager>,
    id: String,
    cols: u16,
    rows: u16,
) -> Result<(), String> {
    manager.resize(&id, cols, rows)
}

#[tauri::command]
pub fn terminal_stop(manager: tauri::State<'_, TerminalManager>, id: String) -> Result<(), String> {
    manager.stop(&id)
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
}
