use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, Output};

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager};

const MAX_DIFF_BYTES: usize = 2 * 1024 * 1024;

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
    pub additions: usize,
    pub deletions: usize,
    pub binary: bool,
    pub untracked: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct GitDiffSnapshot {
    pub path: String,
    pub branch: String,
    pub head: String,
    pub clean: bool,
    pub files: Vec<GitDiffFile>,
    pub patch: String,
    pub truncated: bool,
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

fn parse_status_files(text: &str) -> Vec<(String, String, Option<String>, bool)> {
    let mut files = Vec::new();
    for line in text.lines() {
        if line.len() < 4 || line.starts_with("## ") {
            continue;
        }
        let status = line[..2].trim().to_string();
        let raw_path = line[3..].trim();
        if raw_path.is_empty() {
            continue;
        }
        let untracked = status == "??";
        let (old_path, path) = if let Some((old, new)) = raw_path.split_once(" -> ") {
            (
                Some(old.trim_matches('"').to_string()),
                new.trim_matches('"').to_string(),
            )
        } else {
            (None, raw_path.trim_matches('"').to_string())
        };
        files.push((path, status, old_path, untracked));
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

#[tauri::command]
pub fn git_workspace_open(repo_path: String) -> Result<GitWorkspace, String> {
    let root = canonical_repo(&repo_path)?;
    let (current_branch, current_head) = current_branch_and_head(&root)?;
    let list = ensure_success(
        command_output(&root, &["worktree", "list", "--porcelain"])?,
        "读取 Worktree 列表",
    )?;
    let entries = parse_worktree_porcelain(&String::from_utf8_lossy(&list.stdout));
    let mut worktrees = Vec::with_capacity(entries.len());
    for (index, entry) in entries.into_iter().enumerate() {
        let path = fs::canonicalize(&entry.path).unwrap_or_else(|_| PathBuf::from(&entry.path));
        let is_current = path == root;
        worktrees.push(worktree_info(
            &path,
            index == 0,
            is_current,
            entry.detached,
            entry.branch,
            entry.head,
        ));
    }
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
pub fn git_worktree_create(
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
    let workspace = git_workspace_open(dest_text.clone())?;
    workspace
        .worktrees
        .into_iter()
        .find(|item| item.is_current)
        .ok_or_else(|| "Worktree 已创建，但无法读取其状态".into())
}

#[tauri::command]
pub fn git_worktree_remove(path: String, force: bool) -> Result<(), String> {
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

#[tauri::command]
pub fn git_diff_snapshot(path: String) -> Result<GitDiffSnapshot, String> {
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

    let mut files = Vec::with_capacity(status_files.len());
    for (file_path, status_code, old_path, untracked) in status_files {
        let (additions, deletions, binary) =
            numstat.get(&file_path).copied().unwrap_or((0, 0, false));
        files.push(GitDiffFile {
            path: file_path,
            old_path,
            status: status_code,
            additions,
            deletions,
            binary,
            untracked,
        });
    }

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
    let truncated = bytes.len() > MAX_DIFF_BYTES;
    let slice = if truncated {
        &bytes[..MAX_DIFF_BYTES]
    } else {
        &bytes[..]
    };
    let mut patch = String::from_utf8_lossy(slice).into_owned();
    if truncated {
        patch.push_str("\n\n… Diff 超过 2 MiB，已截断。\n");
    }

    Ok(GitDiffSnapshot {
        path: root.to_string_lossy().into_owned(),
        branch,
        head,
        clean: !status_summary.dirty,
        files,
        patch,
        truncated,
    })
}

#[tauri::command]
pub fn git_merge_into(source_path: String, target_path: String) -> Result<GitMergeResult, String> {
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
pub fn git_merge_abort(target_path: String) -> Result<(), String> {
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
        assert_eq!(files[0].0, "src/main.rs");
        assert!(files[1].3);
        assert_eq!(files[2].2.as_deref(), Some("old.txt"));
        assert_eq!(files[2].0, "new.txt");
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
            "agent-registry-worktree-test-{}-{stamp}",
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
        let workspace = git_workspace_open(linked_text.clone()).unwrap();
        assert_eq!(workspace.worktrees.len(), 2);
        assert!(workspace
            .worktrees
            .iter()
            .any(|item| item.is_current && item.branch == "feature/test"));

        std::fs::write(linked.join("README.md"), "feature\n").unwrap();
        let diff = git_diff_snapshot(linked_text.clone()).unwrap();
        assert!(!diff.clean);
        assert!(diff.patch.contains("+feature"));
        git(&linked, &["add", "README.md"]);
        git(&linked, &["commit", "-m", "feature change"]);

        let merged = git_merge_into(linked_text, root.to_string_lossy().into_owned()).unwrap();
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
