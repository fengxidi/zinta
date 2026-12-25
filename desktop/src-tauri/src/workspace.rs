use std::cmp::Ordering;
use std::collections::HashMap;
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::{Command, Output};

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager};

const MAX_DIFF_BYTES: usize = 2 * 1024 * 1024;
const MAX_FILE_BYTES: usize = 1024 * 1024;
const MAX_DIRECTORY_ENTRIES: usize = 500;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct GitWorktree {
    pub path: String,
    pub head: String,
    pub branch: String,
    pub is_main: bool,
    pub is_current: bool,
    pub is_detached: bool,
    pub dirty: bool,
    pub changed_files: usize,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub ahead: Option<usize>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub behind: Option<usize>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct GitWorkspace {
    pub repo_path: String,
    pub repo_name: String,
    pub current_branch: String,
    pub current_head: String,
    pub worktrees: Vec<GitWorktree>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct GitDiffFile {
    pub path: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub old_path: Option<String>,
    pub status: String,
    pub index_status: String,
    pub worktree_status: String,
    pub additions: usize,
    pub deletions: usize,
    pub binary: bool,
    pub untracked: bool,
    pub conflicted: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct GitDiffSnapshot {
    pub path: String,
    pub branch: String,
    pub head: String,
    pub clean: bool,
    pub files: Vec<GitDiffFile>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct GitMergeResult {
    pub ok: bool,
    pub conflict: bool,
    pub message: String,
    pub output: String,
    pub conflict_files: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct GitFileDiff {
    pub path: String,
    pub patch: String,
    pub additions: usize,
    pub deletions: usize,
    pub binary: bool,
    pub truncated: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ProjectEntry {
    pub name: String,
    pub path: String,
    pub kind: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub size: Option<u64>,
    pub symlink: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ProjectDirectory {
    pub path: String,
    pub entries: Vec<ProjectEntry>,
    pub truncated: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ProjectFile {
    pub path: String,
    pub content: String,
    pub binary: bool,
    pub truncated: bool,
    pub size: u64,
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct PorcelainWorktree {
    path: String,
    head: String,
    branch: String,
    detached: bool,
}

#[derive(Debug, Default, PartialEq, Eq)]
struct StatusSummary {
    dirty: bool,
    changed_files: usize,
    ahead: Option<usize>,
    behind: Option<usize>,
}

fn command_output(path: &Path, args: &[&str]) -> Result<Output, String> {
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
        .map_err(|error| format!("工作区后台任务执行失败: {error}"))?
}

fn ensure_success(output: Output, context: &str) -> Result<Output, String> {
    if output.status.success() {
        Ok(output)
    } else {
        let detail = String::from_utf8_lossy(&output.stderr).trim().to_string();
        Err(if detail.is_empty() {
            format!("{context}失败")
        } else {
            format!("{context}失败: {detail}")
        })
    }
}

fn canonical_repo(path: &str) -> Result<PathBuf, String> {
    let input = PathBuf::from(path.trim());
    if path.trim().is_empty() {
        return Err("仓库路径不能为空".into());
    }
    let canonical = fs::canonicalize(&input)
        .map_err(|e| format!("无法访问仓库目录 {}: {e}", input.display()))?;
    if !canonical.is_dir() {
        return Err(format!("仓库路径不是目录: {}", canonical.display()));
    }
    let output = ensure_success(
        command_output(&canonical, &["rev-parse", "--show-toplevel"])?,
        "检查 Git 仓库",
    )?;
    let root = String::from_utf8_lossy(&output.stdout).trim().to_string();
    if root.is_empty() {
        return Err("当前目录不是 Git 仓库".into());
    }
    fs::canonicalize(root).map_err(|e| format!("无法解析仓库根目录: {e}"))
}

fn current_branch_and_head(root: &Path) -> Result<(String, String), String> {
    let head = ensure_success(
        command_output(root, &["rev-parse", "--short=12", "HEAD"])?,
        "读取当前 HEAD",
    )?;
    let head = String::from_utf8_lossy(&head.stdout).trim().to_string();
    let branch = command_output(root, &["symbolic-ref", "--quiet", "--short", "HEAD"])?;
    let branch = if branch.status.success() {
        String::from_utf8_lossy(&branch.stdout).trim().to_string()
    } else {
        "HEAD".to_string()
    };
    Ok((branch, head))
}

fn parse_status_summary(text: &str) -> StatusSummary {
    let mut summary = StatusSummary::default();
    for line in text.lines() {
        if line.starts_with("## ") {
            if let Some(start) = line.find('[') {
                if let Some(end) = line.rfind(']') {
                    let meta = &line[start + 1..end];
                    for part in meta.split(',') {
                        let mut words = part.trim().split_whitespace();
                        match (
                            words.next(),
                            words.next().and_then(|v| v.parse::<usize>().ok()),
                        ) {
                            (Some("ahead"), Some(value)) => summary.ahead = Some(value),
                            (Some("behind"), Some(value)) => summary.behind = Some(value),
                            _ => {}
                        }
                    }
                }
            }
            continue;
        }
        if !line.trim().is_empty() {
            summary.dirty = true;
            summary.changed_files += 1;
        }
    }
    summary
}

fn parse_worktree_porcelain(text: &str) -> Vec<PorcelainWorktree> {
    let mut result = Vec::new();
    let mut path = String::new();
    let mut head = String::new();
    let mut branch = String::new();
    let mut detached = false;

    let flush = |result: &mut Vec<PorcelainWorktree>,
                 path: &mut String,
                 head: &mut String,
                 branch: &mut String,
                 detached: &mut bool| {
        if !path.is_empty() {
            result.push(PorcelainWorktree {
                path: std::mem::take(path),
                head: std::mem::take(head),
                branch: std::mem::take(branch),
                detached: std::mem::take(detached),
            });
        }
    };

    for line in text.lines().chain(std::iter::once("")) {
        if line.trim().is_empty() {
            flush(
                &mut result,
                &mut path,
                &mut head,
                &mut branch,
                &mut detached,
            );
            continue;
        }
        if let Some(value) = line.strip_prefix("worktree ") {
            path = value.to_string();
        } else if let Some(value) = line.strip_prefix("HEAD ") {
            head = value.chars().take(12).collect();
        } else if let Some(value) = line.strip_prefix("branch ") {
            branch = value
                .strip_prefix("refs/heads/")
                .unwrap_or(value)
                .to_string();
        } else if line == "detached" {
            detached = true;
            branch = "HEAD".into();
        }
    }
    result
}

struct ParsedStatusFile {
    path: String,
    status: String,
    index_status: String,
    worktree_status: String,
    old_path: Option<String>,
    untracked: bool,
    conflicted: bool,
}

fn parse_status_files(text: &str) -> Vec<ParsedStatusFile> {
    let mut files = Vec::new();
    for line in text.lines() {
        if line.len() < 4 || line.starts_with("## ") {
            continue;
        }
        let raw_status = &line[..2];
        let status = raw_status.trim().to_string();
        let index_status = raw_status.chars().next().unwrap_or(' ').to_string();
        let worktree_status = raw_status.chars().nth(1).unwrap_or(' ').to_string();
        let raw_path = line[3..].trim();
        if raw_path.is_empty() {
            continue;
        }
        let untracked = raw_status == "??";
        let conflicted = matches!(raw_status, "DD" | "AU" | "UD" | "UA" | "DU" | "AA" | "UU");
        let (old_path, path) = if let Some((old, new)) = raw_path.split_once(" -> ") {
            (
                Some(old.trim_matches('"').to_string()),
                new.trim_matches('"').to_string(),
            )
        } else {
            (None, raw_path.trim_matches('"').to_string())
        };
        files.push(ParsedStatusFile {
            path,
            status,
            index_status,
            worktree_status,
            old_path,
            untracked,
            conflicted,
        });
    }
    files
}

fn parse_numstat(text: &str) -> HashMap<String, (usize, usize, bool)> {
    let mut map = HashMap::new();
    for line in text.lines() {
        let mut parts = line.splitn(3, '\t');
        let Some(add) = parts.next() else { continue };
        let Some(del) = parts.next() else { continue };
        let Some(raw_path) = parts.next() else {
            continue;
        };
        let path = raw_path
            .rsplit(" => ")
            .next()
            .unwrap_or(raw_path)
            .trim_matches('"')
            .to_string();
        let binary = add == "-" || del == "-";
        let additions = add.parse::<usize>().unwrap_or(0);
        let deletions = del.parse::<usize>().unwrap_or(0);
        map.insert(path, (additions, deletions, binary));
    }
    map
}

fn parse_conflict_files(text: &str) -> Vec<String> {
    text.lines()
        .map(str::trim)
        .filter(|line| !line.is_empty())
        .map(ToOwned::to_owned)
        .collect()
}

fn normalize_relative_path(value: &str) -> Result<PathBuf, String> {
    let normalized = value.trim().replace('\\', "/");
    if normalized.is_empty() {
        return Ok(PathBuf::new());
    }
    let path = PathBuf::from(normalized);
    if path.is_absolute()
        || path
            .components()
            .any(|component| !matches!(component, std::path::Component::Normal(_)))
    {
        return Err("路径必须位于当前工作区内".into());
    }
    Ok(path)
}

fn normalized_relative_text(value: &str) -> Result<String, String> {
    let path = normalize_relative_path(value)?;
    Ok(path
        .components()
        .map(|component| component.as_os_str().to_string_lossy())
        .collect::<Vec<_>>()
        .join("/"))
}

fn resolve_existing_inside(
    root: &Path,
    relative: &str,
    allow_root: bool,
) -> Result<PathBuf, String> {
    let relative = normalize_relative_path(relative)?;
    if !allow_root && relative.as_os_str().is_empty() {
        return Err("文件路径不能为空".into());
    }
    let candidate = if relative.as_os_str().is_empty() {
        root.to_path_buf()
    } else {
        root.join(&relative)
    };
    let canonical = fs::canonicalize(&candidate)
        .map_err(|error| format!("无法访问工作区路径 {}: {error}", candidate.display()))?;
    if !canonical.starts_with(root) {
        return Err("路径不能超出当前工作区".into());
    }
    Ok(canonical)
}

fn read_limited_file(path: &Path, limit: usize) -> Result<(Vec<u8>, bool), String> {
    let file = fs::File::open(path).map_err(|error| format!("读取文件失败: {error}"))?;
    let mut bytes = Vec::new();
    file.take((limit + 1) as u64)
        .read_to_end(&mut bytes)
        .map_err(|error| format!("读取文件失败: {error}"))?;
    let truncated = bytes.len() > limit;
    if truncated {
        bytes.truncate(limit);
    }
    Ok((bytes, truncated))
}

fn is_binary_bytes(bytes: &[u8]) -> bool {
    bytes.iter().take(8192).any(|byte| *byte == 0)
}

fn build_untracked_patch(
    root: &Path,
    relative: &str,
) -> Result<(String, usize, bool, bool), String> {
    let relative = normalized_relative_text(relative)?;
    if relative.is_empty() {
        return Err("文件路径不能为空".into());
    }
    let path = resolve_existing_inside(root, &relative, false)?;
    let metadata = fs::metadata(&path).map_err(|error| format!("读取文件信息失败: {error}"))?;
    if !metadata.is_file() {
        return Err("只能查看文件差异".into());
    }
    let (bytes, truncated) = read_limited_file(&path, MAX_DIFF_BYTES)?;
    let header = format!("diff --git a/{relative} b/{relative}\nnew file mode 100644\n");
    if is_binary_bytes(&bytes) {
        return Ok((
            format!("{header}Binary files /dev/null and b/{relative} differ\n"),
            0,
            true,
            truncated,
        ));
    }

    let content = String::from_utf8_lossy(&bytes);
    let mut lines: Vec<&str> = if content.is_empty() {
        Vec::new()
    } else {
        content.split('\n').collect()
    };
    let no_newline = !content.is_empty() && !content.ends_with('\n');
    if content.ends_with('\n') {
        lines.pop();
    }
    let additions = lines.len();
    let mut patch = format!("{header}--- /dev/null\n+++ b/{relative}\n");
    if additions > 0 {
        patch.push_str(&format!("@@ -0,0 +1,{additions} @@\n"));
        for (index, line) in lines.iter().enumerate() {
            patch.push('+');
            patch.push_str(line);
            patch.push('\n');
            if no_newline && index + 1 == additions {
                patch.push_str("\\ No newline at end of file\n");
            }
        }
    }
    Ok((patch, additions, false, truncated))
}

fn diff_stats(patch: &str) -> (usize, usize) {
    let mut additions = 0;
    let mut deletions = 0;
    for line in patch.lines() {
        if line.starts_with('+') && !line.starts_with("+++") {
            additions += 1;
        } else if line.starts_with('-') && !line.starts_with("---") {
            deletions += 1;
        }
    }
    (additions, deletions)
}

fn is_binary_patch(patch: &str) -> bool {
    patch.contains("Binary files ") || patch.contains("GIT binary patch")
}

fn natural_cmp(left: &str, right: &str) -> Ordering {
    let left_chars: Vec<char> = left.chars().collect();
    let right_chars: Vec<char> = right.chars().collect();
    let mut left_index = 0;
    let mut right_index = 0;

    while left_index < left_chars.len() && right_index < right_chars.len() {
        if left_chars[left_index].is_ascii_digit() && right_chars[right_index].is_ascii_digit() {
            let left_start = left_index;
            let right_start = right_index;
            while left_index < left_chars.len() && left_chars[left_index].is_ascii_digit() {
                left_index += 1;
            }
            while right_index < right_chars.len() && right_chars[right_index].is_ascii_digit() {
                right_index += 1;
            }
            let left_number: u128 = left_chars[left_start..left_index]
                .iter()
                .collect::<String>()
                .parse()
                .unwrap_or(0);
            let right_number: u128 = right_chars[right_start..right_index]
                .iter()
                .collect::<String>()
                .parse()
                .unwrap_or(0);
            if left_number != right_number {
                return left_number.cmp(&right_number);
            }
            continue;
        }

        let left_char = left_chars[left_index].to_ascii_lowercase();
        let right_char = right_chars[right_index].to_ascii_lowercase();
        if left_char != right_char {
            return left_char.cmp(&right_char);
        }
        left_index += 1;
        right_index += 1;
    }

    left_chars.len().cmp(&right_chars.len())
}

fn validate_branch(branch: &str, repo: &Path) -> Result<String, String> {
    let value = branch.trim();
    if value.is_empty() {
        return Err("分支名不能为空".into());
    }
    if value.starts_with('-') || value.chars().any(|c| c.is_whitespace() || c.is_control()) {
        return Err("分支名包含不安全字符".into());
    }
    let output = command_output(repo, &["check-ref-format", "--branch", value])?;
    if !output.status.success() {
        return Err("分支名不符合 Git 命名规则".into());
    }
    Ok(value.to_string())
}

fn branch_slug(branch: &str) -> String {
    let slug = branch
        .chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() || c == '-' || c == '_' {
                c
            } else {
                '-'
            }
        })
        .collect::<String>()
        .trim_matches('-')
        .to_string();
    if slug.is_empty() {
        "worktree".into()
    } else {
        slug
    }
}

fn worktree_info(
    path: &Path,
    is_main: bool,
    is_current: bool,
    detached: bool,
    branch: String,
    head: String,
) -> GitWorktree {
    let summary = command_output(path, &["status", "--porcelain=v1", "--branch"])
        .ok()
        .and_then(|out| {
            if out.status.success() {
                Some(parse_status_summary(&String::from_utf8_lossy(&out.stdout)))
            } else {
                None
            }
        })
        .unwrap_or_default();
    GitWorktree {
        path: path.to_string_lossy().into_owned(),
        head,
        branch,
        is_main,
        is_current,
        is_detached: detached,
        dirty: summary.dirty,
        changed_files: summary.changed_files,
        ahead: summary.ahead,
        behind: summary.behind,
    }
}

fn git_workspace_open_impl(repo_path: String) -> Result<GitWorkspace, String> {
    let root = canonical_repo(&repo_path)?;
    let list = ensure_success(
        command_output(&root, &["worktree", "list", "--porcelain"])?,
        "读取 Worktree 列表",
    )?;
    let entries = parse_worktree_porcelain(&String::from_utf8_lossy(&list.stdout));
    let current_entry = entries
        .iter()
        .find(|entry| {
            fs::canonicalize(&entry.path)
                .map(|path| path == root)
                .unwrap_or(false)
        })
        .or_else(|| entries.first());
    let current_head = current_entry
        .map(|entry| entry.head.clone())
        .unwrap_or_default();
    let current_branch = current_entry
        .map(|entry| {
            if entry.detached {
                "HEAD".to_string()
            } else {
                entry.branch.clone()
            }
        })
        .unwrap_or_else(|| "HEAD".to_string());
    let worktrees = std::thread::scope(|scope| {
        let root_ref = &root;
        let handles: Vec<_> = entries
            .into_iter()
            .enumerate()
            .map(|(index, entry)| {
                scope.spawn(move || {
                    let path = fs::canonicalize(&entry.path)
                        .unwrap_or_else(|_| PathBuf::from(&entry.path));
                    worktree_info(
                        &path,
                        index == 0,
                        path.as_path() == root_ref.as_path(),
                        entry.detached,
                        entry.branch,
                        entry.head,
                    )
                })
            })
            .collect();
        handles
            .into_iter()
            .map(|handle| handle.join().expect("worktree status worker panicked"))
            .collect::<Vec<_>>()
    });
    let repo_name = root
        .file_name()
        .and_then(|name| name.to_str())
        .unwrap_or("repository")
        .to_string();
    Ok(GitWorkspace {
        repo_path: root.to_string_lossy().into_owned(),
        repo_name,
        current_branch,
        current_head,
        worktrees,
    })
}

#[tauri::command]
pub async fn git_workspace_open(repo_path: String) -> Result<GitWorkspace, String> {
    blocking(move || git_workspace_open_impl(repo_path)).await
}

#[tauri::command]
pub async fn git_worktree_create(
    app: AppHandle,
    repo_path: String,
    branch: String,
    base: Option<String>,
) -> Result<GitWorktree, String> {
    blocking(move || git_worktree_create_impl(app, repo_path, branch, base)).await
}

fn git_worktree_create_impl(
    app: AppHandle,
    repo_path: String,
    branch: String,
    base: Option<String>,
) -> Result<GitWorktree, String> {
    let root = canonical_repo(&repo_path)?;
    let branch = validate_branch(&branch, &root)?;
    let base = base.unwrap_or_else(|| "HEAD".into());
    let base = base.trim().to_string();
    if base.is_empty() || base.starts_with('-') {
        return Err("基线引用不合法".into());
    }
    let repo_name = root
        .file_name()
        .and_then(|name| name.to_str())
        .unwrap_or("repository");
    let data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("无法确定应用数据目录: {e}"))?;
    let parent = data_dir.join("worktrees").join(repo_name);
    fs::create_dir_all(&parent).map_err(|e| format!("创建 Worktree 根目录失败: {e}"))?;
    let destination = parent.join(branch_slug(&branch));
    if destination.exists() {
        return Err(format!("目标 Worktree 已存在: {}", destination.display()));
    }
    let dest_text = destination.to_string_lossy().into_owned();
    ensure_success(
        command_output(
            &root,
            &["worktree", "add", "-b", &branch, &dest_text, &base],
        )?,
        "创建 Worktree",
    )?;
    let workspace = git_workspace_open_impl(dest_text.clone())?;
    workspace
        .worktrees
        .into_iter()
        .find(|item| item.is_current)
        .ok_or_else(|| "Worktree 已创建，但无法读取其状态".into())
}

#[tauri::command]
pub async fn git_worktree_remove(path: String, force: bool) -> Result<(), String> {
    blocking(move || git_worktree_remove_impl(path, force)).await
}

fn git_worktree_remove_impl(path: String, force: bool) -> Result<(), String> {
    let target = fs::canonicalize(&path).map_err(|e| format!("无法访问 Worktree {}: {e}", path))?;
    let list = ensure_success(
        command_output(&target, &["worktree", "list", "--porcelain"])?,
        "读取 Worktree 列表",
    )?;
    let entries = parse_worktree_porcelain(&String::from_utf8_lossy(&list.stdout));
    let Some(main) = entries.first() else {
        return Err("没有找到主 Worktree".into());
    };
    let main_path = fs::canonicalize(&main.path).unwrap_or_else(|_| PathBuf::from(&main.path));
    if target == main_path {
        return Err("不能删除主 Worktree".into());
    }
    let target_text = target.to_string_lossy().into_owned();
    let mut args = vec!["worktree", "remove"];
    if force {
        args.push("--force");
    }
    args.push(&target_text);
    ensure_success(command_output(&main_path, &args)?, "删除 Worktree")?;
    Ok(())
}

fn git_diff_snapshot_impl(path: String) -> Result<GitDiffSnapshot, String> {
    let root = canonical_repo(&path)?;
    let (branch, head) = current_branch_and_head(&root)?;
    let status = ensure_success(
        command_output(&root, &["status", "--porcelain=v1", "--branch"])?,
        "读取 Git 状态",
    )?;
    let status_text = String::from_utf8_lossy(&status.stdout).into_owned();
    let status_summary = parse_status_summary(&status_text);
    let status_files = parse_status_files(&status_text);

    let numstat = command_output(&root, &["diff", "--numstat", "HEAD"])
        .ok()
        .filter(|out| out.status.success())
        .map(|out| parse_numstat(&String::from_utf8_lossy(&out.stdout)))
        .unwrap_or_default();

    let files = status_files
        .into_iter()
        .map(|status_file| {
            let (additions, deletions, binary) = numstat
                .get(&status_file.path)
                .copied()
                .unwrap_or((0, 0, false));
            GitDiffFile {
                path: status_file.path,
                old_path: status_file.old_path,
                status: status_file.status,
                index_status: status_file.index_status,
                worktree_status: status_file.worktree_status,
                additions,
                deletions,
                binary,
                untracked: status_file.untracked,
                conflicted: status_file.conflicted,
            }
        })
        .collect();

    Ok(GitDiffSnapshot {
        path: root.to_string_lossy().into_owned(),
        branch,
        head,
        clean: !status_summary.dirty,
        files,
    })
}

#[tauri::command]
pub async fn git_diff_snapshot(path: String) -> Result<GitDiffSnapshot, String> {
    blocking(move || git_diff_snapshot_impl(path)).await
}

fn git_combined_diff_impl(path: String) -> Result<GitFileDiff, String> {
    let root = canonical_repo(&path)?;
    let status = ensure_success(
        command_output(&root, &["status", "--porcelain=v1"])?,
        "读取 Git 状态",
    )?;
    let status_files = parse_status_files(&String::from_utf8_lossy(&status.stdout));

    let patch_output = command_output(
        &root,
        &["diff", "--no-ext-diff", "--no-color", "--unified=3", "HEAD"],
    )?;
    let patch_output = if patch_output.status.success() {
        patch_output
    } else {
        command_output(
            &root,
            &["diff", "--no-ext-diff", "--no-color", "--unified=3"],
        )?
    };
    let bytes = patch_output.stdout;
    let mut truncated = bytes.len() > MAX_DIFF_BYTES;
    let slice = if truncated {
        &bytes[..MAX_DIFF_BYTES]
    } else {
        &bytes[..]
    };
    let mut patch = String::from_utf8_lossy(slice).into_owned();

    if !truncated {
        for file in status_files.iter().filter(|file| file.untracked) {
            let Ok((untracked_patch, _, _, file_truncated)) =
                build_untracked_patch(&root, &file.path)
            else {
                continue;
            };
            if patch.len() + untracked_patch.len() > MAX_DIFF_BYTES {
                truncated = true;
                break;
            }
            patch.push_str(&untracked_patch);
            if file_truncated {
                truncated = true;
            }
        }
    }
    if truncated {
        patch.push_str("\n\n… Diff 超过 2 MiB，已截断。\n");
    }
    let (additions, deletions) = diff_stats(&patch);
    let binary = is_binary_patch(&patch);

    Ok(GitFileDiff {
        path: root.to_string_lossy().into_owned(),
        patch,
        additions,
        deletions,
        binary,
        truncated,
    })
}

#[tauri::command]
pub async fn git_combined_diff(path: String) -> Result<GitFileDiff, String> {
    blocking(move || git_combined_diff_impl(path)).await
}

fn git_file_diff_impl(
    path: String,
    file_path: String,
    untracked: bool,
) -> Result<GitFileDiff, String> {
    let root = canonical_repo(&path)?;
    let relative = normalized_relative_text(&file_path)?;
    if relative.is_empty() {
        return Err("文件路径不能为空".into());
    }

    if untracked {
        let (patch, additions, binary, truncated) = build_untracked_patch(&root, &relative)?;
        return Ok(GitFileDiff {
            path: relative,
            patch,
            additions,
            deletions: 0,
            binary,
            truncated,
        });
    }

    let mut output = command_output(
        &root,
        &[
            "diff",
            "--no-ext-diff",
            "--no-color",
            "--unified=3",
            "HEAD",
            "--",
            &relative,
        ],
    )?;
    if !output.status.success() {
        output = command_output(
            &root,
            &[
                "diff",
                "--no-ext-diff",
                "--no-color",
                "--unified=3",
                "--",
                &relative,
            ],
        )?;
    }
    let output = ensure_success(output, "读取文件差异")?;
    let bytes = output.stdout;
    let truncated = bytes.len() > MAX_DIFF_BYTES;
    let slice = if truncated {
        &bytes[..MAX_DIFF_BYTES]
    } else {
        &bytes[..]
    };
    let mut patch = String::from_utf8_lossy(slice).into_owned();
    if truncated {
        patch.push_str("\n\n… 文件 Diff 超过 2 MiB，已截断。\n");
    }
    let (additions, deletions) = diff_stats(&patch);
    let binary = is_binary_patch(&patch);

    Ok(GitFileDiff {
        path: relative,
        patch,
        additions,
        deletions,
        binary,
        truncated,
    })
}

#[tauri::command]
pub async fn git_file_diff(
    path: String,
    file_path: String,
    untracked: bool,
) -> Result<GitFileDiff, String> {
    blocking(move || git_file_diff_impl(path, file_path, untracked)).await
}

fn project_list_directory_impl(
    worktree_path: String,
    relative_path: String,
) -> Result<ProjectDirectory, String> {
    let root = canonical_repo(&worktree_path)?;
    let relative = normalized_relative_text(&relative_path)?;
    let directory = resolve_existing_inside(&root, &relative, true)?;
    let metadata =
        fs::metadata(&directory).map_err(|error| format!("读取目录信息失败: {error}"))?;
    if !metadata.is_dir() {
        return Err("项目路径不是目录".into());
    }

    let mut entries = Vec::new();
    let mut truncated = false;
    let read_dir = fs::read_dir(&directory).map_err(|error| format!("读取目录失败: {error}"))?;
    for entry in read_dir {
        let entry = entry.map_err(|error| format!("读取目录项失败: {error}"))?;
        let name = entry.file_name().to_string_lossy().into_owned();
        if name == ".git" {
            continue;
        }
        let file_type = entry
            .file_type()
            .map_err(|error| format!("读取目录项类型失败: {error}"))?;
        let symlink = file_type.is_symlink();
        let kind = if file_type.is_dir() {
            "directory"
        } else {
            "file"
        };
        let size = if kind == "file" {
            entry.metadata().ok().map(|meta| meta.len())
        } else {
            None
        };
        let path = if relative.is_empty() {
            name.clone()
        } else {
            format!("{relative}/{name}")
        };
        entries.push(ProjectEntry {
            name,
            path,
            kind: kind.to_string(),
            size,
            symlink,
        });
        if entries.len() >= MAX_DIRECTORY_ENTRIES {
            truncated = true;
            break;
        }
    }

    entries.sort_by(|left, right| {
        let left_directory = left.kind == "directory";
        let right_directory = right.kind == "directory";
        right_directory
            .cmp(&left_directory)
            .then_with(|| natural_cmp(&left.name, &right.name))
    });

    Ok(ProjectDirectory {
        path: relative,
        entries,
        truncated,
    })
}

#[tauri::command]
pub async fn project_list_directory(
    worktree_path: String,
    relative_path: String,
) -> Result<ProjectDirectory, String> {
    blocking(move || project_list_directory_impl(worktree_path, relative_path)).await
}

fn project_read_file_impl(
    worktree_path: String,
    relative_path: String,
) -> Result<ProjectFile, String> {
    let root = canonical_repo(&worktree_path)?;
    let relative = normalized_relative_text(&relative_path)?;
    if relative.is_empty() {
        return Err("文件路径不能为空".into());
    }
    let path = resolve_existing_inside(&root, &relative, false)?;
    let metadata = fs::metadata(&path).map_err(|error| format!("读取文件信息失败: {error}"))?;
    if !metadata.is_file() {
        return Err("只能读取文件".into());
    }
    let (bytes, truncated) = read_limited_file(&path, MAX_FILE_BYTES)?;
    let binary = is_binary_bytes(&bytes);
    let content = if binary {
        String::new()
    } else {
        String::from_utf8_lossy(&bytes).into_owned()
    };
    Ok(ProjectFile {
        path: relative,
        content,
        binary,
        truncated,
        size: metadata.len(),
    })
}

#[tauri::command]
pub async fn project_read_file(
    worktree_path: String,
    relative_path: String,
) -> Result<ProjectFile, String> {
    blocking(move || project_read_file_impl(worktree_path, relative_path)).await
}

#[tauri::command]
pub async fn git_merge_into(
    source_path: String,
    target_path: String,
) -> Result<GitMergeResult, String> {
    blocking(move || git_merge_into_impl(source_path, target_path)).await
}

fn git_merge_into_impl(source_path: String, target_path: String) -> Result<GitMergeResult, String> {
    let source = canonical_repo(&source_path)?;
    let target = canonical_repo(&target_path)?;
    let target_status = ensure_success(
        command_output(&target, &["status", "--porcelain"])?,
        "检查目标 Worktree",
    )?;
    if !String::from_utf8_lossy(&target_status.stdout)
        .trim()
        .is_empty()
    {
        return Err("目标 Worktree 有未提交改动，请先提交或清理后再合并".into());
    }
    let branch_output = ensure_success(
        command_output(&source, &["symbolic-ref", "--quiet", "--short", "HEAD"])?,
        "读取来源分支",
    )?;
    let branch = String::from_utf8_lossy(&branch_output.stdout)
        .trim()
        .to_string();
    if branch.is_empty() {
        return Err("来源 Worktree 处于 detached HEAD，无法确定要合并的分支".into());
    }
    let merge = command_output(&target, &["merge", "--no-edit", &branch])?;
    let mut output = String::from_utf8_lossy(&merge.stdout).into_owned();
    let stderr = String::from_utf8_lossy(&merge.stderr);
    if !stderr.trim().is_empty() {
        if !output.is_empty() {
            output.push('\n');
        }
        output.push_str(stderr.trim());
    }
    if merge.status.success() {
        return Ok(GitMergeResult {
            ok: true,
            conflict: false,
            message: format!("已将 {branch} 合并到目标 Worktree"),
            output: output.trim().to_string(),
            conflict_files: Vec::new(),
        });
    }
    let conflicts = command_output(&target, &["diff", "--name-only", "--diff-filter=U"])
        .ok()
        .filter(|out| out.status.success())
        .map(|out| parse_conflict_files(&String::from_utf8_lossy(&out.stdout)))
        .unwrap_or_default();
    let conflict = !conflicts.is_empty();
    Ok(GitMergeResult {
        ok: false,
        conflict,
        message: if conflict {
            "合并产生冲突，请解决后提交，或中止合并".into()
        } else {
            "合并失败".into()
        },
        output: output.trim().to_string(),
        conflict_files: conflicts,
    })
}

#[tauri::command]
pub async fn git_merge_abort(target_path: String) -> Result<(), String> {
    blocking(move || git_merge_abort_impl(target_path)).await
}

fn git_merge_abort_impl(target_path: String) -> Result<(), String> {
    let target = canonical_repo(&target_path)?;
    ensure_success(command_output(&target, &["merge", "--abort"])?, "中止合并")?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_worktree_porcelain() {
        let text = "worktree /repo\nHEAD 1111111111111111111111111111111111111111\nbranch refs/heads/main\n\nworktree /repo-wt\nHEAD 2222222222222222222222222222222222222222\nbranch refs/heads/feature/a\n\nworktree /detached\nHEAD 3333333333333333333333333333333333333333\ndetached\n";
        let parsed = parse_worktree_porcelain(text);
        assert_eq!(parsed.len(), 3);
        assert_eq!(parsed[0].branch, "main");
        assert_eq!(parsed[1].branch, "feature/a");
        assert!(parsed[2].detached);
        assert_eq!(parsed[2].head, "333333333333");
    }

    #[test]
    fn parses_status_summary_and_files() {
        let text = "## feature/a...origin/feature/a [ahead 2, behind 1]\n M src/main.rs\n?? notes.md\nR  old.txt -> new.txt\n";
        let summary = parse_status_summary(text);
        assert!(summary.dirty);
        assert_eq!(summary.changed_files, 3);
        assert_eq!(summary.ahead, Some(2));
        assert_eq!(summary.behind, Some(1));
        let files = parse_status_files(text);
        assert_eq!(files[0].path, "src/main.rs");
        assert_eq!(files[0].index_status, " ");
        assert_eq!(files[0].worktree_status, "M");
        assert!(!files[0].untracked);
        assert!(files[1].untracked);
        assert_eq!(files[2].old_path.as_deref(), Some("old.txt"));
        assert_eq!(files[2].path, "new.txt");
        assert_eq!(files[2].index_status, "R");
    }

    #[test]
    fn sorts_paths_naturally_and_rejects_escape_paths() {
        assert_eq!(natural_cmp("file9", "file10"), Ordering::Less);
        assert_eq!(natural_cmp("File2", "file10"), Ordering::Less);
        assert!(normalize_relative_path("../secret").is_err());
        assert!(normalize_relative_path("/tmp/secret").is_err());
        assert_eq!(
            normalized_relative_text("src/./main.rs").unwrap(),
            "src/main.rs"
        );
    }

    #[test]
    fn parses_numstat_including_binary_and_rename() {
        let parsed =
            parse_numstat("12\t3\tsrc/a.rs\n-\t-\tassets/logo.png\n1\t2\told.txt => new.txt\n");
        assert_eq!(parsed.get("src/a.rs"), Some(&(12, 3, false)));
        assert_eq!(parsed.get("assets/logo.png"), Some(&(0, 0, true)));
        assert_eq!(parsed.get("new.txt"), Some(&(1, 2, false)));
    }

    #[test]
    fn opens_diffs_and_merges_a_linked_worktree() {
        use std::time::{SystemTime, UNIX_EPOCH};

        let stamp = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!(
            "zinta-worktree-test-{}-{stamp}",
            std::process::id()
        ));
        let linked = root.with_extension("linked");
        std::fs::create_dir_all(&root).unwrap();
        let git = |path: &Path, args: &[&str]| {
            let output = Command::new("git")
                .arg("-C")
                .arg(path)
                .args(args)
                .output()
                .unwrap();
            assert!(
                output.status.success(),
                "git {} failed: {}",
                args.join(" "),
                String::from_utf8_lossy(&output.stderr)
            );
        };
        git(&root, &["init", "-b", "main"]);
        git(&root, &["config", "user.email", "test@example.com"]);
        git(&root, &["config", "user.name", "Test User"]);
        std::fs::write(root.join("README.md"), "base\n").unwrap();
        git(&root, &["add", "README.md"]);
        git(&root, &["commit", "-m", "initial"]);

        let linked_text = linked.to_string_lossy().into_owned();
        git(
            &root,
            &[
                "worktree",
                "add",
                "-b",
                "feature/test",
                &linked_text,
                "HEAD",
            ],
        );
        let workspace = git_workspace_open_impl(linked_text.clone()).unwrap();
        assert_eq!(workspace.worktrees.len(), 2);
        assert!(workspace
            .worktrees
            .iter()
            .any(|item| item.is_current && item.branch == "feature/test"));

        std::fs::write(linked.join("README.md"), "feature\n").unwrap();
        std::fs::create_dir_all(linked.join("src")).unwrap();
        std::fs::write(linked.join("notes.md"), "untracked\n").unwrap();
        std::fs::write(linked.join("src/2.txt"), "two\n").unwrap();
        std::fs::write(linked.join("src/10.txt"), "ten\n").unwrap();
        let diff = git_diff_snapshot_impl(linked_text.clone()).unwrap();
        assert!(!diff.clean);
        let combined = git_combined_diff_impl(linked_text.clone()).unwrap();
        assert!(combined.patch.contains("+feature"));
        assert!(combined.patch.contains("+untracked"));
        let untracked_diff =
            git_file_diff_impl(linked_text.clone(), "notes.md".into(), true).unwrap();
        assert_eq!(untracked_diff.additions, 1);
        assert!(untracked_diff.patch.contains("+untracked"));
        let root_listing = project_list_directory_impl(linked_text.clone(), String::new()).unwrap();
        assert_eq!(root_listing.entries[0].kind, "directory");
        let src_listing = project_list_directory_impl(linked_text.clone(), "src".into()).unwrap();
        assert_eq!(src_listing.entries[0].name, "2.txt");
        assert_eq!(src_listing.entries[1].name, "10.txt");
        let notes = project_read_file_impl(linked_text.clone(), "notes.md".into()).unwrap();
        assert_eq!(notes.content, "untracked\n");
        assert!(project_read_file_impl(linked_text.clone(), "../README.md".into()).is_err());
        git(&linked, &["add", "README.md"]);
        git(&linked, &["commit", "-m", "feature change"]);

        let merged = git_merge_into_impl(linked_text, root.to_string_lossy().into_owned()).unwrap();
        assert!(merged.ok);
        assert_eq!(
            std::fs::read_to_string(root.join("README.md")).unwrap(),
            "feature\n"
        );

        let _ = std::fs::remove_dir_all(&root);
        let _ = std::fs::remove_dir_all(&linked);
    }

    #[test]
    fn branch_slug_is_filesystem_safe() {
        assert_eq!(branch_slug("feature/agent/ui"), "feature-agent-ui");
        assert_eq!(branch_slug("修复/问题"), "worktree");
    }
}
