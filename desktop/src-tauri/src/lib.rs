use std::fs::{self, OpenOptions};
use std::io::{BufRead, BufReader, Write};
use std::os::unix::fs::{OpenOptionsExt, PermissionsExt};
use std::os::unix::net::UnixStream;
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::{mpsc, Arc, Mutex};
use std::thread;
use std::time::Duration;

use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tauri::{AppHandle, Emitter, Manager, RunEvent, State};
use tauri_plugin_dialog::DialogExt;

mod checkpoint;
mod terminal;
mod workspace;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
struct ReadyInfo {
    event: String,
    mode: String,
    url: Option<String>,
    token: Option<String>,
    control_socket: Option<String>,
    pid: u32,
    #[serde(skip_serializing_if = "Option::is_none")]
    history_storage: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct DesktopConfig {
    mode: String,
    data_dir: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    listen: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    hub_url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    runner_key: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    claim_filter: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    history_storage: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ProfileRecord {
    id: String,
    name: String,
    hub_url: String,
    token: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    runner_key: Option<String>,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct RunnerRequest {
    hub_url: String,
    runner_key: String,
    claim_filter: Option<String>,
}

#[derive(Debug, Default)]
struct ServiceInner {
    generation: u64,
    child: Option<Child>,
    stdin: Option<ChildStdin>,
    ready: Option<ReadyInfo>,
}

#[derive(Clone, Default)]
struct ServiceManager {
    inner: Arc<Mutex<ServiceInner>>,
}

impl ServiceManager {
    fn install(&self, child: Child, stdin: Option<ChildStdin>) -> u64 {
        let mut inner = self.inner.lock().expect("service state poisoned");
        inner.generation = inner.generation.wrapping_add(1);
        inner.child = Some(child);
        inner.stdin = stdin;
        inner.ready = None;
        inner.generation
    }

    fn mark_ready(&self, generation: u64, ready: &ReadyInfo) {
        let mut inner = self.inner.lock().expect("service state poisoned");
        if inner.generation == generation {
            inner.ready = Some(ready.clone());
        }
    }

    fn mark_exited(&self, generation: u64) -> bool {
        let mut inner = self.inner.lock().expect("service state poisoned");
        if inner.generation != generation {
            return false;
        }
        inner.ready = None;
        inner.stdin = None;
        if let Some(mut child) = inner.child.take() {
            let _ = child.wait();
        }
        true
    }

    fn ready(&self) -> Option<ReadyInfo> {
        self.inner
            .lock()
            .expect("service state poisoned")
            .ready
            .clone()
    }

    fn stop(&self) -> Result<(), String> {
        let (child, stdin) = {
            let mut inner = self.inner.lock().expect("service state poisoned");
            inner.generation = inner.generation.wrapping_add(1);
            inner.ready = None;
            (inner.child.take(), inner.stdin.take())
        };
        drop(stdin);
        if let Some(mut child) = child {
            let _ = child.kill();
            let _ = child.wait();
        }
        Ok(())
    }
}

#[tauri::command]
async fn start_local_service(
    app: AppHandle,
    manager: State<'_, ServiceManager>,
    history_storage: Option<String>,
) -> Result<ReadyInfo, String> {
    let data_dir = app_data_dir(&app)?.join("local");
    let cfg = DesktopConfig {
        mode: "local".into(),
        data_dir: data_dir.to_string_lossy().into_owned(),
        listen: Some("127.0.0.1:0".into()),
        hub_url: None,
        runner_key: None,
        claim_filter: None,
        history_storage,
    };
    let manager = manager.inner().clone();
    tauri::async_runtime::spawn_blocking(move || spawn_sidecar(&app, &manager, cfg))
        .await
        .map_err(|e| format!("启动 Sidecar 后台任务失败: {e}"))?
}

#[tauri::command]
async fn start_remote_runner(
    app: AppHandle,
    manager: State<'_, ServiceManager>,
    request: RunnerRequest,
) -> Result<ReadyInfo, String> {
    let data_dir = app_data_dir(&app)?.join("remote-runner");
    let cfg = DesktopConfig {
        mode: "remote-runner".into(),
        data_dir: data_dir.to_string_lossy().into_owned(),
        listen: None,
        hub_url: Some(request.hub_url),
        runner_key: Some(request.runner_key),
        claim_filter: request.claim_filter,
        history_storage: None,
    };
    let manager = manager.inner().clone();
    tauri::async_runtime::spawn_blocking(move || spawn_sidecar(&app, &manager, cfg))
        .await
        .map_err(|e| format!("启动远程 Runner 后台任务失败: {e}"))?
}

#[tauri::command]
async fn stop_service(manager: State<'_, ServiceManager>) -> Result<(), String> {
    let manager = manager.inner().clone();
    // Killing and reaping a child process can block on slow or stuck sidecars.
    // Keep it off Tauri's UI thread so switching modes and restarting never freeze.
    tauri::async_runtime::spawn_blocking(move || manager.stop())
        .await
        .map_err(|e| format!("停止服务后台任务执行失败: {e}"))?
}

#[tauri::command]
fn service_status(manager: State<'_, ServiceManager>) -> Option<ReadyInfo> {
    manager.ready()
}

#[tauri::command]
async fn runner_control(
    manager: State<'_, ServiceManager>,
    request: Value,
) -> Result<Value, String> {
    let ready = manager
        .ready()
        .ok_or_else(|| "本地 Runner 尚未启动".to_string())?;
    let sock = ready
        .control_socket
        .ok_or_else(|| "当前服务没有 Runner 控制通道".to_string())?;
    // Session discovery and history replay can scan large local transcript
    // stores. Never run the blocking Unix-socket round-trip on Tauri's UI
    // thread, otherwise selecting an Agent freezes the whole window.
    tauri::async_runtime::spawn_blocking(move || runner_control_on_socket(&sock, &request))
        .await
        .map_err(|e| format!("Runner 控制后台任务执行失败: {e}"))?
}

fn runner_control_on_socket(sock: &str, payload: &Value) -> Result<Value, String> {
    let mut stream = UnixStream::connect(Path::new(sock))
        .map_err(|e| format!("连接 Runner 控制通道失败: {e}"))?;
    stream
        .set_read_timeout(Some(Duration::from_secs(30)))
        .map_err(|e| e.to_string())?;
    stream
        .set_write_timeout(Some(Duration::from_secs(10)))
        .map_err(|e| e.to_string())?;

    if !payload.is_object() {
        return Err("Runner 控制请求必须是 JSON 对象".into());
    }
    if payload.get("op").is_none() {
        return Err("Runner 控制请求缺少 op".into());
    }
    let line = serde_json::to_string(payload).map_err(|e| e.to_string())?;
    stream
        .write_all(line.as_bytes())
        .and_then(|_| stream.write_all(b"\n"))
        .map_err(|e| format!("写入 Runner 控制请求失败: {e}"))?;

    let mut reader = BufReader::new(stream);
    let mut response = String::new();
    reader
        .read_line(&mut response)
        .map_err(|e| format!("读取 Runner 控制响应失败: {e}"))?;
    if response.trim().is_empty() {
        return Err("Runner 控制通道返回空响应".into());
    }
    serde_json::from_str(&response).map_err(|e| format!("解析 Runner 控制响应失败: {e}"))
}

#[tauri::command]
async fn load_profiles(app: AppHandle) -> Result<Vec<ProfileRecord>, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let path = profiles_path(&app)?;
        if !path.exists() {
            return Ok(Vec::new());
        }
        let raw = fs::read_to_string(&path).map_err(|e| format!("读取连接配置失败: {e}"))?;
        serde_json::from_str(&raw).map_err(|e| format!("解析连接配置失败: {e}"))
    })
    .await
    .map_err(|e| format!("读取连接配置后台任务执行失败: {e}"))?
}

#[tauri::command]
async fn save_profiles(app: AppHandle, profiles: Vec<ProfileRecord>) -> Result<(), String> {
    // write_private_file calls sync_all(), which may stall for noticeable periods
    // on slow disks. Persist connection profiles without occupying the WebView thread.
    tauri::async_runtime::spawn_blocking(move || {
        let path = profiles_path(&app)?;
        let raw = serde_json::to_vec_pretty(&profiles).map_err(|e| e.to_string())?;
        write_private_file(&path, &raw)
    })
    .await
    .map_err(|e| format!("保存连接配置后台任务执行失败: {e}"))?
}

#[tauri::command]
async fn pick_directory(app: AppHandle) -> Result<Option<String>, String> {
    // Never call blocking_pick_folder from a Tauri command: on Linux it can
    // block the GTK main loop so the dialog never appears. The callback API
    // schedules the native dialog correctly and lets this command await it.
    let (tx, rx) = tokio::sync::oneshot::channel();
    app.dialog().file().pick_folder(move |picked| {
        let result = match picked {
            None => Ok(None),
            Some(path) => path
                .into_path()
                .map(|p| Some(p.to_string_lossy().into_owned()))
                .map_err(|e| format!("无法读取所选目录: {e}")),
        };
        let _ = tx.send(result);
    });
    rx.await.map_err(|_| "目录选择窗口已关闭".to_string())?
}

#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
struct PickedAttachment {
    name: String,
    path: String,
    kind: String,
    mime_type: String,
    size: u64,
}

fn attachment_media(path: &Path) -> (&'static str, String) {
    let ext = path
        .extension()
        .and_then(|value| value.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();
    let image = match ext.as_str() {
        "png" => Some("image/png"),
        "jpg" | "jpeg" => Some("image/jpeg"),
        "gif" => Some("image/gif"),
        "webp" => Some("image/webp"),
        "bmp" => Some("image/bmp"),
        "svg" => Some("image/svg+xml"),
        "heic" => Some("image/heic"),
        _ => None,
    };
    if let Some(mime) = image {
        return ("image", mime.to_string());
    }
    let mime = match ext.as_str() {
        "txt" | "log" => "text/plain",
        "md" | "markdown" => "text/markdown",
        "json" => "application/json",
        "yaml" | "yml" => "application/yaml",
        "toml" => "application/toml",
        "xml" => "application/xml",
        "csv" => "text/csv",
        "html" => "text/html",
        "css" => "text/css",
        "js" | "jsx" | "ts" | "tsx" => "text/javascript",
        "py" => "text/x-python",
        "go" => "text/x-go",
        "rs" => "text/x-rust",
        "java" => "text/x-java-source",
        "c" | "h" | "cpp" | "hpp" => "text/x-c",
        "sh" => "text/x-shellscript",
        "sql" => "application/sql",
        _ => "application/octet-stream",
    };
    ("file", mime.to_string())
}

#[tauri::command]
async fn pick_attachments(app: AppHandle) -> Result<Vec<PickedAttachment>, String> {
    let (tx, rx) = tokio::sync::oneshot::channel();
    app.dialog().file().pick_files(move |picked| {
        let result = match picked {
            None => Ok(Vec::new()),
            Some(files) => {
                let mut attachments = Vec::with_capacity(files.len());
                let mut error = None;
                for file in files {
                    let path = match file.into_path() {
                        Ok(path) => path,
                        Err(e) => {
                            error = Some(format!("无法读取所选文件: {e}"));
                            break;
                        }
                    };
                    let metadata = match fs::metadata(&path) {
                        Ok(metadata) => metadata,
                        Err(e) => {
                            error = Some(format!("读取文件信息失败 {}: {e}", path.display()));
                            break;
                        }
                    };
                    if !metadata.is_file() {
                        continue;
                    }
                    let name = path
                        .file_name()
                        .and_then(|value| value.to_str())
                        .unwrap_or("file")
                        .to_string();
                    let (kind, mime_type) = attachment_media(&path);
                    attachments.push(PickedAttachment {
                        name,
                        path: path.to_string_lossy().into_owned(),
                        kind: kind.to_string(),
                        mime_type,
                        size: metadata.len(),
                    });
                }
                match error {
                    Some(error) => Err(error),
                    None => Ok(attachments),
                }
            }
        };
        let _ = tx.send(result);
    });
    rx.await.map_err(|_| "文件选择窗口已关闭".to_string())?
}

fn spawn_sidecar(
    app: &AppHandle,
    manager: &ServiceManager,
    cfg: DesktopConfig,
) -> Result<ReadyInfo, String> {
    manager.stop()?;
    let binary = resolve_sidecar_path()?;
    let data_dir = app_data_dir(app)?;
    ensure_private_dir(&data_dir)?;
    let config_path = data_dir.join("sidecar-config.json");
    let raw = serde_json::to_vec(&cfg).map_err(|e| e.to_string())?;
    write_private_file(&config_path, &raw)?;

    let mut command = Command::new(&binary);
    command
        .arg("desktop-service")
        .arg("--config")
        .arg(&config_path)
        .arg("--parent-stdin")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    let mut child = command
        .spawn()
        .map_err(|e| format!("启动 Sidecar 失败 ({}): {e}", binary.display()))?;
    let stdin = child.stdin.take();
    let stdout = child
        .stdout
        .take()
        .ok_or_else(|| "Sidecar stdout 不可用".to_string())?;
    let stderr = child
        .stderr
        .take()
        .ok_or_else(|| "Sidecar stderr 不可用".to_string())?;
    let generation = manager.install(child, stdin);

    let (ready_tx, ready_rx) = mpsc::channel::<Result<ReadyInfo, String>>();
    let stdout_app = app.clone();
    let stdout_manager = manager.clone();
    thread::spawn(move || {
        let reader = BufReader::new(stdout);
        let mut sent_ready = false;
        for line in reader.lines() {
            let Ok(line) = line else { break };
            let Ok(value) = serde_json::from_str::<Value>(&line) else {
                let _ = stdout_app.emit("service-log", line);
                continue;
            };
            if value.get("event").and_then(Value::as_str) == Some("ready") {
                match parse_ready_line(&line) {
                    Ok(ready) => {
                        stdout_manager.mark_ready(generation, &ready);
                        if !sent_ready {
                            let _ = ready_tx.send(Ok(ready));
                            sent_ready = true;
                        }
                    }
                    Err(err) => {
                        let _ = ready_tx.send(Err(format!("Sidecar ready 消息无效: {err}")));
                    }
                }
            }
            let _ = stdout_app.emit("service-event", value);
        }
        let was_current = stdout_manager.mark_exited(generation);
        if !sent_ready {
            let _ = ready_tx.send(Err("Sidecar 在就绪前退出".into()));
        }
        if was_current {
            let _ = stdout_app.emit("service-exit", json!({"generation": generation}));
        }
    });

    let stderr_app = app.clone();
    thread::spawn(move || {
        let reader = BufReader::new(stderr);
        for line in reader.lines().flatten() {
            let _ = stderr_app.emit("service-log", line);
        }
    });

    let ready = match ready_rx.recv_timeout(Duration::from_secs(20)) {
        Ok(Ok(ready)) => ready,
        Ok(Err(err)) => {
            let _ = manager.stop();
            return Err(err);
        }
        Err(_) => {
            let _ = manager.stop();
            return Err("等待 Sidecar 就绪超时".into());
        }
    };

    // The sidecar has already loaded its config before emitting ready.
    let _ = fs::remove_file(&config_path);
    Ok(ready)
}

fn resolve_sidecar_path() -> Result<PathBuf, String> {
    if let Ok(path) = std::env::var("ZINTA_SIDECAR") {
        let path = PathBuf::from(path);
        if path.is_file() {
            return Ok(path);
        }
        return Err(format!(
            "ZINTA_SIDECAR 指向的文件不存在: {}",
            path.display()
        ));
    }

    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            let candidate = dir.join("zinta");
            if candidate.is_file() {
                return Ok(candidate);
            }
        }
    }

    let manifest = PathBuf::from(env!("CARGO_MANIFEST_DIR"));
    let binaries = manifest.join("binaries");
    if let Ok(entries) = fs::read_dir(&binaries) {
        for entry in entries.flatten() {
            let path = entry.path();
            let name = path.file_name().and_then(|n| n.to_str()).unwrap_or("");
            if path.is_file() && name.starts_with("zinta-") {
                return Ok(path);
            }
        }
    }

    let project_binary = manifest.join("../../bin/zinta");
    if project_binary.is_file() {
        return Ok(project_binary.canonicalize().unwrap_or(project_binary));
    }
    Err("找不到 Go Sidecar；请先执行 npm run sidecar 或设置 ZINTA_SIDECAR".into())
}

fn app_data_dir(app: &AppHandle) -> Result<PathBuf, String> {
    app.path()
        .app_data_dir()
        .map_err(|e| format!("无法确定应用数据目录: {e}"))
}

fn profiles_path(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = app
        .path()
        .app_config_dir()
        .map_err(|e| format!("无法确定应用配置目录: {e}"))?;
    ensure_private_dir(&dir)?;
    Ok(dir.join("profiles.json"))
}

fn ensure_private_dir(path: &Path) -> Result<(), String> {
    fs::create_dir_all(path).map_err(|e| format!("创建目录失败: {e}"))?;
    fs::set_permissions(path, fs::Permissions::from_mode(0o700))
        .map_err(|e| format!("设置目录权限失败: {e}"))
}

fn write_private_file(path: &Path, bytes: &[u8]) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        ensure_private_dir(parent)?;
    }
    let mut file = OpenOptions::new()
        .create(true)
        .write(true)
        .truncate(true)
        .mode(0o600)
        .open(path)
        .map_err(|e| format!("写入文件失败 {}: {e}", path.display()))?;
    file.write_all(bytes)
        .map_err(|e| format!("写入文件失败 {}: {e}", path.display()))?;
    file.sync_all()
        .map_err(|e| format!("同步文件失败 {}: {e}", path.display()))?;
    fs::set_permissions(path, fs::Permissions::from_mode(0o600))
        .map_err(|e| format!("设置文件权限失败 {}: {e}", path.display()))?;
    Ok(())
}

fn parse_ready_line(line: &str) -> Result<ReadyInfo, String> {
    let value: Value = serde_json::from_str(line).map_err(|e| e.to_string())?;
    if value.get("event").and_then(Value::as_str) != Some("ready") {
        return Err("不是 ready 事件".into());
    }
    serde_json::from_value(value).map_err(|e| e.to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_go_ready_event() {
        let ready = parse_ready_line(
            r#"{"event":"ready","mode":"local","url":"http://127.0.0.1:43121","token":"agt_x","controlSocket":"/tmp/control.sock","pid":42}"#,
        )
        .unwrap();
        assert_eq!(ready.mode, "local");
        assert_eq!(ready.url.as_deref(), Some("http://127.0.0.1:43121"));
        assert_eq!(ready.control_socket.as_deref(), Some("/tmp/control.sock"));
        assert_eq!(ready.pid, 42);
    }

    #[test]
    fn runner_control_round_trips_json_over_unix_socket() {
        use std::os::unix::net::UnixListener;

        let path = std::env::temp_dir().join(format!(
            "zinta-control-test-{}-{}.sock",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        let _ = fs::remove_file(&path);
        let listener = UnixListener::bind(&path).unwrap();
        let server = thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            let mut line = String::new();
            BufReader::new(stream.try_clone().unwrap())
                .read_line(&mut line)
                .unwrap();
            let request: Value = serde_json::from_str(&line).unwrap();
            assert_eq!(request["op"], "status");
            stream
                .write_all(br#"{"ok":true,"status":{"connected":true}}"#)
                .unwrap();
            stream.write_all(b"\n").unwrap();
        });

        let response =
            runner_control_on_socket(path.to_str().unwrap(), &json!({"op": "status"})).unwrap();
        assert_eq!(response["ok"], true);
        server.join().unwrap();
        let _ = fs::remove_file(&path);
    }

    #[test]
    fn serializes_sidecar_config_as_camel_case() {
        let cfg = DesktopConfig {
            mode: "remote-runner".into(),
            data_dir: "/tmp/runner".into(),
            listen: None,
            hub_url: Some("https://hub.example".into()),
            runner_key: Some("agt_secret".into()),
            claim_filter: None,
            history_storage: None,
        };
        let value = serde_json::to_value(cfg).unwrap();
        assert_eq!(value["dataDir"], "/tmp/runner");
        assert_eq!(value["hubUrl"], "https://hub.example");
        assert_eq!(value["runnerKey"], "agt_secret");
        assert!(value.get("listen").is_none());
    }
}

#[cfg(target_os = "linux")]
fn ensure_linux_input_method_module_available() {
    let module = match std::env::var("GTK_IM_MODULE") {
        Ok(value) => value,
        Err(_) => return,
    };
    let module = module.trim();
    if module.is_empty() || module == "simple" {
        return;
    }
    let Some(cache) = std::env::var_os("GTK_IM_MODULE_FILE") else {
        return;
    };
    let Ok(content) = fs::read_to_string(&cache) else {
        return;
    };
    let module_file = format!("im-{module}.so");
    let quoted_module = format!("\"{module}\"");
    if content.contains(&module_file) || content.contains(&quoted_module) {
        return;
    }
    // AppImage bundles that were built without the host's IM frontend only ship
    // a partial GTK immodules cache. Drop it so GTK can fall back to the host
    // modules (for example fcitx/fcitx5 or ibus installed on the user's system).
    std::env::remove_var("GTK_IM_MODULE_FILE");
}

pub fn run() {
    #[cfg(target_os = "linux")]
    ensure_linux_input_method_module_available();
    let manager = ServiceManager::default();
    let terminal_manager = terminal::TerminalManager::default();
    let terminal_manager_for_exit = terminal_manager.clone();
    let app = tauri::Builder::default()
        .manage(manager)
        .manage(terminal_manager)
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| {
            if let Some(window) = app.get_webview_window("main") {
                let _ = window.show();
                let _ = window.set_focus();
            }
        }))
        .plugin(tauri_plugin_http::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_notification::init())
        .invoke_handler(tauri::generate_handler![
            start_local_service,
            start_remote_runner,
            stop_service,
            service_status,
            runner_control,
            load_profiles,
            save_profiles,
            pick_directory,
            pick_attachments,
            workspace::git_workspace_open,
            workspace::git_worktree_create,
            workspace::git_worktree_remove,
            workspace::git_diff_snapshot,
            workspace::git_combined_diff,
            workspace::git_file_diff,
            workspace::project_list_directory,
            workspace::project_read_file,
            workspace::git_merge_into,
            workspace::git_merge_abort,
            checkpoint::git_checkpoint_capture,
            checkpoint::git_checkpoint_restore,
            terminal::terminal_start,
            terminal::terminal_write,
            terminal::terminal_resize,
            terminal::terminal_stop
        ])
        .build(tauri::generate_context!())
        .expect("failed to build Zinta desktop application");

    app.run(move |app_handle, event| {
        if matches!(event, RunEvent::Exit | RunEvent::ExitRequested { .. }) {
            if let Some(manager) = app_handle.try_state::<ServiceManager>() {
                let _ = manager.stop();
            }
            terminal_manager_for_exit.stop_all();
        }
    });
}
