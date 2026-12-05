package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var reAnsi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripAnsi(s string) string {
	return reAnsi.ReplaceAllString(s, "")
}

func envFromMap(m map[string]string) func(string) string {
	return func(key string) string {
		return m[key]
	}
}

func TestRenderGitBranchQuotaContextAndModelEffort(t *testing.T) {
	cfgDir := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "settle")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	payload := `{
		"workspace": { "current_dir": "` + filepath.ToSlash(projDir) + `" },
		"vcs": { "branch": "main" },
		"dangerously_skip_permissions": true,
		"context_window": { "used_percentage": 7.9 },
		"quota": {
			"gemini-weekly": { "remaining_fraction": 0.87, "reset_in_seconds": 400000 },
			"gemini-5h": { "remaining_fraction": 0.85, "reset_in_seconds": 15000 }
		},
		"model": { "display_name": "Gemini 4 Hydrogen (High)", "effort": "high" }
	}`

	out := stripAnsi(renderStatusline([]byte(payload), "", envFromMap(map[string]string{
		"AGY_CONFIG_DIR":         cfgDir,
		"AGY_DISABLE_PROC_CHECK": "1",
	})))

	want := strings.Join([]string{
		"settle(main)  [skip-perm]  [default]",
		"7.9% ctx  usage(87%w, 85%fh)",
		"Gemini 4 Hydrogen(high)",
	}, "\n")

	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestReadsSetCycleModeAndSkipPermFromLatestLog(t *testing.T) {
	cfgDir := t.TempDir()
	logDir := filepath.Join(cfgDir, "log")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}

	logBody := strings.Join([]string{
		"I1127 18:00:00.000 1 overrides.go:64] --dangerously-skip-permissions: auto-approving",
		"I1127 18:00:05.000 1 manager.go:1796] SetCycleMode called: accept-edits",
		"I1127 18:00:06.000 1 manager.go:1796] SetCycleMode called: plan",
	}, "\n")
	if err := os.WriteFile(filepath.Join(logDir, "cli-20261127_180000.log"), []byte(logBody), 0o644); err != nil {
		t.Fatal(err)
	}

	appDir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}

	payload := `{"workspace":{"current_dir":"` + filepath.ToSlash(appDir) + `"},"context_window":{"used_percentage":12.0}}`
	out := stripAnsi(renderStatusline([]byte(payload), "", envFromMap(map[string]string{
		"AGY_CONFIG_DIR":         cfgDir,
		"AGY_DISABLE_PROC_CHECK": "1",
	})))

	want := strings.Join([]string{
		"app  [skip-perm]  [plan]",
		"12.0% ctx",
	}, "\n")

	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestEmptySetCycleModeOverridesFallbackToDefault(t *testing.T) {
	cfgDir := t.TempDir()
	logDir := filepath.Join(cfgDir, "log")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}

	logBody := "I1205 10:58:31.000 1 manager.go:1835] SetCycleMode called: plan\nI1205 10:58:31.500 1 manager.go:1835] SetCycleMode called: \n"
	if err := os.WriteFile(filepath.Join(logDir, "cli-20261205_105820.log"), []byte(logBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(`{"agentMode":"auto","model":"Gemini 4 Hydrogen (XHigh)"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	appDir := filepath.Join(t.TempDir(), "app")
	_ = os.MkdirAll(appDir, 0o755)
	payload := `{"workspace":{"current_dir":"` + filepath.ToSlash(appDir) + `"}}`

	out := stripAnsi(renderStatusline([]byte(payload), "", envFromMap(map[string]string{
		"AGY_CONFIG_DIR":         cfgDir,
		"AGY_DISABLE_PROC_CHECK": "1",
	})))

	want := strings.Join([]string{
		"app  [default]",
		"0.0% ctx",
		"Gemini 4 Hydrogen(xhigh)",
	}, "\n")

	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestDetectsVenvAndGitBranchFromDisk(t *testing.T) {
	cfgDir := t.TempDir()
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".git", "HEAD"), []byte("ref: refs/heads/feat/test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proj, ".venv"), 0o755); err != nil {
		t.Fatal(err)
	}

	payload := `{"workspace":{"current_dir":"` + filepath.ToSlash(proj) + `"},"permission_mode":"acceptEdits","context_window":{"used_percentage":0}}`
	out := stripAnsi(renderStatusline([]byte(payload), "", envFromMap(map[string]string{
		"AGY_CONFIG_DIR":         cfgDir,
		"AGY_DISABLE_PROC_CHECK": "1",
	})))

	want := strings.Join([]string{
		filepath.Base(proj) + "(feat/test)  [accept-edits]  (.venv)",
		"0.0% ctx",
	}, "\n")

	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestDetectsDetachedHeadAndWorktreeGitFile(t *testing.T) {
	cfgDir := t.TempDir()
	root := t.TempDir()
	actualGitDir := filepath.Join(root, "actual-git")
	worktree := filepath.Join(root, "worktree", "sub")
	if err := os.MkdirAll(actualGitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "worktree", ".git"), []byte("gitdir: ../actual-git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(actualGitDir, "HEAD"), []byte("8316b5a184a37003c4671bb2e29b0443b9dc0935\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	payload := `{"workspace":{"current_dir":"` + filepath.ToSlash(worktree) + `"}}`
	out := stripAnsi(renderStatusline([]byte(payload), "", envFromMap(map[string]string{
		"AGY_CONFIG_DIR":         cfgDir,
		"AGY_DISABLE_PROC_CHECK": "1",
	})))

	if !strings.HasPrefix(out, "sub(8316b5a)  [default]") {
		t.Fatalf("expected detached worktree branch, got:\n%s", out)
	}
}

func TestHandlesMalformedStdinGracefully(t *testing.T) {
	cfgDir := t.TempDir()
	out := stripAnsi(renderStatusline([]byte("not json"), filepath.Join(t.TempDir(), "fallback"), envFromMap(map[string]string{
		"AGY_CONFIG_DIR":         cfgDir,
		"AGY_DISABLE_PROC_CHECK": "1",
	})))

	if !strings.Contains(out, "0.0% ctx") {
		t.Fatalf("expected graceful fallback with 0.0%% ctx, got:\n%s", out)
	}
}

func TestParseLinuxPPIDWithSpacesAndParensInComm(t *testing.T) {
	stat := "12345 (my (weird) proc) S 6789 12345 12345 0 -1 4194304"
	ppid, ok := parseLinuxPPID(stat)
	if !ok || ppid != 6789 {
		t.Fatalf("got (%d, %v), want (6789, true)", ppid, ok)
	}
}

func TestQuotaFallbackAndColors(t *testing.T) {
	out := formatQuota(map[string]*quotaBucket{
		"disabled-bucket": {Disabled: true, RemainingFraction: ptr(0.05)},
		"other-bucket":    {RemainingFraction: ptr(0.15)},
	})
	plain := stripAnsi(out)
	if plain != "usage(15%)" {
		t.Fatalf("got %q, want %q", plain, "usage(15%)")
	}
	if !strings.Contains(out, ansiRed+"15%") {
		t.Fatalf("expected red color for <20%% quota, got %q", out)
	}
}

func TestQuotaPerBucketColors(t *testing.T) {
	out := formatQuota(map[string]*quotaBucket{
		"gemini-weekly": {RemainingFraction: ptr(0.72), ResetInSeconds: ptr(400000)},
		"gemini-5h":     {RemainingFraction: ptr(0.33), ResetInSeconds: ptr(15000)},
	})
	want := ansiGray + "usage(" + ansiGreen + "72%w" + ansiGray + ", " + ansiYellow + "33%fh" + ansiGray + ")" + ansiReset
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}

	outRed := formatQuota(map[string]*quotaBucket{
		"gemini-weekly": {RemainingFraction: ptr(0.45), ResetInSeconds: ptr(400000)},
		"gemini-5h":     {RemainingFraction: ptr(0.12), ResetInSeconds: ptr(15000)},
	})
	wantRed := ansiGray + "usage(" + ansiYellow + "45%w" + ansiGray + ", " + ansiRed + "12%fh" + ansiGray + ")" + ansiReset
	if outRed != wantRed {
		t.Fatalf("got %q, want %q", outRed, wantRed)
	}
}

func ptr(v float64) *float64 {
	return &v
}
