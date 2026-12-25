use std::fs;
use std::path::{Component, Path, PathBuf};
use std::process::Command;

use base64::{engine::general_purpose::STANDARD, Engine};
use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager};

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct CheckpointFile {
    path: String,
    exists: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    content_base64: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct CheckpointRecord {
    worktree_path: String,
    files: Vec<CheckpointFile>,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct CheckpointCapture {
    checkpoint_id: String,
    file_count: usize,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct CheckpointRestore {
    restored: Vec<String>,
}

fn checkpoint_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("无法确定应用数据目录: {e}"))?
        .join("checkpoints");
    fs::create_dir_all(&dir).map_err(|e| format!("创建 checkpoint 目录失败: {e}"))?;
    Ok(dir)
}

fn checkpoint_path(app: &AppHandle, id: &str) -> Result<PathBuf, String> {
    if id.trim().is_empty() || id.contains('/') || id.contains('\\') || id.contains("..") {
        return Err("无效的 checkpoint id".into());
    }
    Ok(checkpoint_dir(app)?.join(format!("{id}.json")))
}

fn git(path: &Path, args: &[&str]) -> Result<std::process::Output, String> {
    Command::new("git")
        .arg("-C")
        .arg(path)
        .args(args)
        .output()
        .map_err(|e| format!("执行 git {} 失败: {e}", args.join(" ")))
}

async fn blocking<T, F>(operation: F) -> Result<T, String>
where
    T: Send + 'static,
    F: FnOnce() -> Result<T, String> + Send + 'static,
{
    tauri::async_runtime::spawn_blocking(operation)
        .await
        .map_err(|error| format!("Checkpoint 后台任务执行失败: {error}"))?
}

fn safe_relative(path: &str) -> Result<PathBuf, String> {
    let value = Path::new(path);
    if value.is_absolute() {
        return Err(format!("不允许绝对路径: {path}"));
    }
    for component in value.components() {
        if matches!(
            component,
            Component::ParentDir | Component::RootDir | Component::Prefix(_)
        ) {
            return Err(format!("不允许越界路径: {path}"));
        }
    }
    Ok(value.to_path_buf())
}

fn status_paths(worktree: &Path) -> Result<Vec<(String, bool)>, String> {
    let output = git(
        worktree,
        &["status", "--porcelain=v1", "-z", "--untracked-files=all"],
    )?;
    if !output.status.success() {
        return Err(String::from_utf8_lossy(&output.stderr).trim().to_string());
    }
    let mut parts = output
        .stdout
        .split(|byte| *byte == 0)
        .filter(|part| !part.is_empty());
    let mut out = Vec::new();
    while let Some(entry) = parts.next() {
        if entry.len() < 4 {
            continue;
        }
        let status = &entry[..2];
        let path = String::from_utf8_lossy(&entry[3..]).to_string();
        out.push((path, true));
        // Rename/copy records carry the old path as the next NUL-separated field.
        if status.contains(&b'R') || status.contains(&b'C') {
            if let Some(old) = parts.next() {
                let old = String::from_utf8_lossy(old).to_string();
                if !old.is_empty() {
                    out.push((old, status.contains(&b'R')));
                }
            }
        }
    }
    Ok(out)
}

fn read_file_base64(path: &Path) -> Result<Option<String>, String> {
    if !path.exists() || !path.is_file() {
        return Ok(None);
    }
    let metadata =
        fs::metadata(path).map_err(|e| format!("读取文件信息失败 {}: {e}", path.display()))?;
    if metadata.len() > 16 * 1024 * 1024 {
        return Err(format!("文件过大，无法建立 checkpoint: {}", path.display()));
    }
    let bytes = fs::read(path).map_err(|e| format!("读取文件失败 {}: {e}", path.display()))?;
    Ok(Some(STANDARD.encode(bytes)))
}

#[tauri::command]
pub async fn git_checkpoint_capture(
    app: AppHandle,
    worktree_path: String,
    checkpoint_id: String,
) -> Result<CheckpointCapture, String> {
    blocking(move || git_checkpoint_capture_impl(app, worktree_path, checkpoint_id)).await
}

fn git_checkpoint_capture_impl(
    app: AppHandle,
    worktree_path: String,
    checkpoint_id: String,
) -> Result<CheckpointCapture, String> {
    let record = capture_record(&worktree_path)?;
    let path = checkpoint_path(&app, &checkpoint_id)?;
    let raw = serde_json::to_vec(&record).map_err(|e| e.to_string())?;
    fs::write(&path, raw).map_err(|e| format!("写入 checkpoint 失败: {e}"))?;
    Ok(CheckpointCapture {
        checkpoint_id,
        file_count: record.files.len(),
    })
}

fn capture_record(worktree_path: &str) -> Result<CheckpointRecord, String> {
    let worktree = fs::canonicalize(PathBuf::from(worktree_path.trim()))
        .map_err(|e| format!("无法访问工作区: {e}"))?;
    if !worktree.is_dir() {
        return Err("工作区不是目录".into());
    }
    let mut files = Vec::new();
    let mut seen = std::collections::HashSet::new();
    for (path, exists_now) in status_paths(&worktree)? {
        if !seen.insert(path.clone()) {
            continue;
        }
        let relative = safe_relative(&path)?;
        let full = worktree.join(&relative);
        let content = if exists_now {
            read_file_base64(&full)?
        } else {
            None
        };
        files.push(CheckpointFile {
            path,
            exists: content.is_some(),
            content_base64: content,
        });
    }
    Ok(CheckpointRecord {
        worktree_path: worktree.to_string_lossy().into_owned(),
        files,
    })
}

#[tauri::command]
pub async fn git_checkpoint_restore(
    app: AppHandle,
    checkpoint_id: String,
    paths: Vec<String>,
) -> Result<CheckpointRestore, String> {
    blocking(move || git_checkpoint_restore_impl(app, checkpoint_id, paths)).await
}

fn git_checkpoint_restore_impl(
    app: AppHandle,
    checkpoint_id: String,
    paths: Vec<String>,
) -> Result<CheckpointRestore, String> {
    let path = checkpoint_path(&app, &checkpoint_id)?;
    let raw = fs::read(&path).map_err(|e| format!("读取 checkpoint 失败: {e}"))?;
    let record: CheckpointRecord = serde_json::from_slice(&raw).map_err(|e| e.to_string())?;
    restore_record(&record, paths)
}

fn restore_record(
    record: &CheckpointRecord,
    paths: Vec<String>,
) -> Result<CheckpointRestore, String> {
    let worktree = fs::canonicalize(PathBuf::from(&record.worktree_path))
        .map_err(|e| format!("无法访问 checkpoint 工作区: {e}"))?;
    let requested = if paths.is_empty() {
        record
            .files
            .iter()
            .map(|file| file.path.clone())
            .collect::<Vec<_>>()
    } else {
        paths
    };
    let mut restored = Vec::new();
    for path in requested {
        let relative = safe_relative(&path)?;
        let full = worktree.join(&relative);
        let baseline = record.files.iter().find(|file| file.path == path);
        if let Some(baseline) = baseline {
            if baseline.exists {
                if let Some(parent) = full.parent() {
                    fs::create_dir_all(parent).map_err(|e| format!("创建目录失败: {e}"))?;
                }
                let bytes = STANDARD
                    .decode(baseline.content_base64.as_deref().unwrap_or(""))
                    .map_err(|e| format!("checkpoint 内容损坏: {e}"))?;
                fs::write(&full, bytes)
                    .map_err(|e| format!("恢复文件失败 {}: {e}", full.display()))?;
            } else if full.exists() {
                fs::remove_file(&full)
                    .map_err(|e| format!("删除新增文件失败 {}: {e}", full.display()))?;
            }
        } else {
            // A clean tracked file is restored from HEAD; a file that did not
            // exist at baseline and was created by the turn is removed.
            let tracked = git(&worktree, &["ls-files", "--error-unmatch", "--", &path])
                .map(|output| output.status.success())
                .unwrap_or(false);
            if tracked {
                let output = git(&worktree, &["checkout", "HEAD", "--", &path])?;
                if !output.status.success() {
                    return Err(format!(
                        "恢复 Git 文件失败 {path}: {}",
                        String::from_utf8_lossy(&output.stderr).trim()
                    ));
                }
            } else if full.exists() {
                fs::remove_file(&full)
                    .map_err(|e| format!("删除新增文件失败 {}: {e}", full.display()))?;
            }
        }
        restored.push(path);
    }
    Ok(CheckpointRestore { restored })
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::{SystemTime, UNIX_EPOCH};

    fn git(path: &Path, args: &[&str]) {
        let status = Command::new("git")
            .arg("-C")
            .arg(path)
            .args(args)
            .status()
            .expect("run git");
        assert!(status.success(), "git {:?} failed", args);
    }

    #[test]
    fn checkpoint_restores_dirty_clean_and_new_files() {
        let root = std::env::temp_dir().join(format!(
            "zinta-checkpoint-{}",
            SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        fs::create_dir_all(&root).unwrap();
        git(&root, &["init", "-q"]);
        git(&root, &["config", "user.email", "test@example.com"]);
        git(&root, &["config", "user.name", "Test"]);
        fs::write(root.join("tracked.txt"), "base\n").unwrap();
        fs::write(root.join("clean.txt"), "clean\n").unwrap();
        git(&root, &["add", "tracked.txt", "clean.txt"]);
        git(&root, &["commit", "-q", "-m", "base"]);

        // Pre-existing dirty and untracked files must be preserved by the checkpoint.
        fs::write(root.join("tracked.txt"), "baseline-dirty\n").unwrap();
        fs::write(root.join("baseline-new.txt"), "baseline-new\n").unwrap();
        let record = capture_record(root.to_str().unwrap()).unwrap();

        // Simulate a turn that changes tracked, clean and new files.
        fs::write(root.join("tracked.txt"), "turn-change\n").unwrap();
        fs::write(root.join("clean.txt"), "turn-clean\n").unwrap();
        fs::write(root.join("turn-new.txt"), "turn-new\n").unwrap();

        restore_record(
            &record,
            vec![
                "tracked.txt".into(),
                "clean.txt".into(),
                "baseline-new.txt".into(),
                "turn-new.txt".into(),
            ],
        )
        .unwrap();
        assert_eq!(
            fs::read_to_string(root.join("tracked.txt")).unwrap(),
            "baseline-dirty\n"
        );
        assert_eq!(
            fs::read_to_string(root.join("clean.txt")).unwrap(),
            "clean\n"
        );
        assert_eq!(
            fs::read_to_string(root.join("baseline-new.txt")).unwrap(),
            "baseline-new\n"
        );
        assert!(!root.join("turn-new.txt").exists());
        let _ = fs::remove_dir_all(root);
    }
}
