package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// ANSI 16-color palette matching statusline.js.
const (
	ansiReset   = "\x1b[0m"
	ansiBold    = "\x1b[1m"
	ansiRed     = "\x1b[91m"
	ansiGreen   = "\x1b[92m"
	ansiYellow  = "\x1b[93m"
	ansiMagenta = "\x1b[95m"
	ansiCyan    = "\x1b[96m"
	ansiWhite   = "\x1b[97m"
	ansiGray    = "\x1b[90m"
)

const (
	maxStdinBytes  = 4 * 1024 * 1024
	logHeadBytes   = 16384
	logChunkBytes  = 65536
	logOverlapByte = 128
)

var (
	reGitHash         = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
	reGitDirLine      = regexp.MustCompile(`(?m)^gitdir:\s*(.+)$`)
	reProcCmdSkipPerm = regexp.MustCompile(`(?:^|\x00)--dangerously-skip-permissions(?:\x00|$)`)
	rePermSkipMode    = regexp.MustCompile(`(?i)^(?:bypass|skip|always[-_]proceed|dontAsk)`)
	reAcceptEdits     = regexp.MustCompile(`(?i)^accept[-_]?edits$`)
	reWeeklyBucket    = regexp.MustCompile(`(?i)weekly|week|7d`)
	reDailyBucket     = regexp.MustCompile(`(?i)daily|day|24h|5h|hourly`)
	reModelEffort     = regexp.MustCompile(`\s+\(([^)]+)\)$`)
	reSetCycleMode    = regexp.MustCompile(`SetCycleMode called:[ \t]*([^\r\n]*)`)
)

type payload struct {
	Workspace                *workspaceInfo          `json:"workspace"`
	Cwd                      string                  `json:"cwd"`
	VCS                      *vcsInfo                `json:"vcs"`
	DangerouslySkipPerms     bool                    `json:"dangerously_skip_permissions"`
	SkipPermissions          bool                    `json:"skip_permissions"`
	PermissionMode           string                  `json:"permission_mode"`
	CycleMode                string                  `json:"cycle_mode"`
	AgentMode                string                  `json:"agent_mode"`
	Mode                     string                  `json:"mode"`
	ContextWindow            *contextWindowInfo      `json:"context_window"`
	Quota                    map[string]*quotaBucket `json:"quota"`
	Model                    *modelInfo              `json:"model"`
}

type workspaceInfo struct {
	CurrentDir string `json:"current_dir"`
}

type vcsInfo struct {
	Branch string `json:"branch"`
}

type contextWindowInfo struct {
	UsedPercentage *float64 `json:"used_percentage"`
}

type quotaBucket struct {
	Disabled          bool     `json:"disabled"`
	RemainingFraction *float64 `json:"remaining_fraction"`
	ResetInSeconds    *float64 `json:"reset_in_seconds"`
}

type modelInfo struct {
	DisplayName string `json:"display_name"`
	ID          string `json:"id"`
	Effort      string `json:"effort"`
}

type cliSettings struct {
	ToolPermission string `json:"toolPermission"`
	AgentMode      string `json:"agentMode"`
	Model          string `json:"model"`
}

type logInfo struct {
	skipPermFromLog bool
	hasCycleMode    bool
	cycleMode       string
}

func main() {
	defer func() {
		if r := recover(); r != nil {
			fmt.Println("agy")
		}
	}()

	raw := readStdinIfPiped(os.Stdin)
	fmt.Println(renderStatusline(raw, "", os.Getenv))
}

// readStdinIfPiped reads stdin when it is not an interactive terminal.
func readStdinIfPiped(f *os.File) []byte {
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxStdinBytes))
	if err != nil {
		return nil
	}
	return data
}

// renderStatusline formats the 3-line status display from JSON stdin and local config.
func renderStatusline(raw []byte, cwdOverride string, getenv func(string) string) string {
	data := parsePayload(raw)
	agyDir := resolveAgyDir(getenv)
	dir := resolveWorkspaceDir(data, cwdOverride, getenv)
	dirName := filepath.Base(dir)
	if dirName == "" || dirName == "." {
		if dir != "" {
			dirName = dir
		}
	}

	branch := ""
	if data.VCS != nil {
		branch = data.VCS.Branch
	}
	if branch == "" && dir != "" && isDir(dir) {
		branch = readGitBranch(dir)
	}

	dirPart := ansiCyan + ansiBold + dirName + ansiReset
	if branch != "" {
		dirPart += ansiGreen + "(" + branch + ")" + ansiReset
	}

	line1 := []string{dirPart}
	settings := readSettings(filepath.Join(agyDir, "settings.json"))
	logs := readLatestLogInfo(filepath.Join(agyDir, "log"))

	if isSkipPermissions(data, settings, logs, getenv) {
		line1 = append(line1, ansiRed+ansiBold+"[skip-perm]"+ansiReset)
	}

	agentMode := resolveAgentMode(data, settings, logs)
	line1 = append(line1, formatAgentMode(agentMode))

	if venv := detectVirtualEnv(dir, getenv); venv != "" {
		line1 = append(line1, ansiYellow+"("+venv+")"+ansiReset)
	}

	line2 := []string{formatContextUsage(data.ContextWindow)}
	if quotaStr := formatQuota(data.Quota); quotaStr != "" {
		line2 = append(line2, quotaStr)
	}

	var line3 []string
	if modelStr := formatModel(data.Model, settings); modelStr != "" {
		line3 = append(line3, modelStr)
	}

	var lines []string
	for _, parts := range [][]string{line1, line2, line3} {
		if len(parts) > 0 {
			lines = append(lines, strings.Join(parts, "  "))
		}
	}
	return strings.Join(lines, "\n")
}

func parsePayload(raw []byte) payload {
	var p payload
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return p
	}
	_ = json.Unmarshal(trimmed, &p)
	return p
}

func resolveAgyDir(getenv func(string) string) string {
	if v := getenv("AGY_CONFIG_DIR"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".gemini", "antigravity-cli")
	}
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

func resolveWorkspaceDir(data payload, cwdOverride string, getenv func(string) string) string {
	if data.Workspace != nil && data.Workspace.CurrentDir != "" {
		return data.Workspace.CurrentDir
	}
	if data.Cwd != "" {
		return data.Cwd
	}
	if pwd := getenv("PWD"); pwd != "" {
		return pwd
	}
	if cwdOverride != "" {
		return cwdOverride
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// readGitBranch walks upward from startDir and reads .git/HEAD without spawning git.
func readGitBranch(startDir string) string {
	cur, err := filepath.Abs(startDir)
	if err != nil {
		return ""
	}
	for cur != "" {
		if gitDir := resolveGitDir(cur); gitDir != "" {
			return parseGitHead(filepath.Join(gitDir, "HEAD"))
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

func resolveGitDir(dir string) string {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotGit
	}
	if !info.Mode().IsRegular() {
		return ""
	}
	raw, err := os.ReadFile(dotGit)
	if err != nil {
		return ""
	}
	m := reGitDirLine.FindSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	target := filepath.FromSlash(strings.TrimSpace(string(m[1])))
	if filepath.IsAbs(target) {
		return target
	}
	return filepath.Join(dir, target)
}

func parseGitHead(headPath string) string {
	raw, err := os.ReadFile(headPath)
	if err != nil {
		return ""
	}
	head := strings.TrimSpace(string(raw))
	const headsPrefix = "ref: refs/heads/"
	if strings.HasPrefix(head, headsPrefix) {
		return head[len(headsPrefix):]
	}
	if strings.HasPrefix(head, "ref: ") {
		parts := strings.Split(head[len("ref: "):], "/")
		return parts[len(parts)-1]
	}
	if reGitHash.MatchString(head) {
		return head[:7]
	}
	return ""
}

func readSettings(settingsPath string) cliSettings {
	var s cliSettings
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	return s
}

// readLatestLogInfo scans the newest cli-*.log file for skip-perm flags and SetCycleMode.
func readLatestLogInfo(logDir string) logInfo {
	var info logInfo
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return info
	}

	latestName := ""
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "cli-") && strings.HasSuffix(name, ".log") && name > latestName {
			latestName = name
		}
	}
	if latestName == "" {
		return info
	}

	f, err := os.Open(filepath.Join(logDir, latestName))
	if err != nil {
		return info
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return info
	}
	fileSize := stat.Size()
	if fileSize <= 0 {
		return info
	}

	headSize := fileSize
	if headSize > logHeadBytes {
		headSize = logHeadBytes
	}
	headBuf := make([]byte, headSize)
	if n, err := f.ReadAt(headBuf, 0); err == nil || err == io.EOF {
		info.skipPermFromLog = bytes.Contains(headBuf[:n], []byte("--dangerously-skip-permissions"))
	}

	end := fileSize
	chunkBuf := make([]byte, logChunkBytes)
	for end > 0 {
		start := end - logChunkBytes
		if start < 0 {
			start = 0
		}
		length := int(end - start)
		n, err := f.ReadAt(chunkBuf[:length], start)
		if err != nil && err != io.EOF {
			break
		}
		matches := reSetCycleMode.FindAllSubmatch(chunkBuf[:n], -1)
		if len(matches) > 0 {
			info.hasCycleMode = true
			info.cycleMode = strings.TrimSpace(string(matches[len(matches)-1][1]))
			break
		}
		if start == 0 {
			break
		}
		end = start + logOverlapByte
	}

	return info
}

func isSkipPermissions(data payload, settings cliSettings, logs logInfo, getenv func(string) string) bool {
	if data.DangerouslySkipPerms || data.SkipPermissions {
		return true
	}
	if data.PermissionMode != "" && rePermSkipMode.MatchString(data.PermissionMode) {
		return true
	}
	if settings.ToolPermission == "always-proceed" {
		return true
	}
	return checkProcAncestorsSkipPerm(getenv) || logs.skipPermFromLog
}

// checkProcAncestorsSkipPerm checks up to 4 parent processes on Linux for --dangerously-skip-permissions.
func checkProcAncestorsSkipPerm(getenv func(string) string) bool {
	if runtime.GOOS != "linux" || getenv("AGY_DISABLE_PROC_CHECK") == "1" {
		return false
	}
	pid := os.Getppid()
	for i := 0; i < 4; i++ {
		if pid <= 1 {
			break
		}
		if cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil {
			if reProcCmdSkipPerm.Match(cmd) {
				return true
			}
		}
		statRaw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			break
		}
		ppid, ok := parseLinuxPPID(string(statRaw))
		if !ok {
			break
		}
		pid = ppid
	}
	return false
}

func parseLinuxPPID(stat string) (int, bool) {
	rparen := strings.LastIndexByte(stat, ')')
	if rparen < 0 || rparen+2 >= len(stat) {
		return 0, false
	}
	fields := strings.Fields(stat[rparen+2:])
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, false
	}
	return ppid, true
}

func resolveAgentMode(data payload, settings cliSettings, logs logInfo) string {
	var rawMode string
	if logs.hasCycleMode {
		rawMode = logs.cycleMode
	} else {
		rawMode = firstNonEmpty(data.CycleMode, data.AgentMode, data.Mode, data.PermissionMode)
		if rawMode == "" {
			rawMode = settings.AgentMode
		}
	}

	mode := strings.TrimSpace(rawMode)
	if mode == "" {
		return "default"
	}
	if reAcceptEdits.MatchString(mode) {
		return "accept-edits"
	}
	return strings.ToLower(mode)
}

func formatAgentMode(mode string) string {
	color := ansiGray
	switch mode {
	case "plan":
		color = ansiCyan
	case "auto":
		color = ansiYellow
	case "accept-edits":
		color = ansiGreen
	}
	return color + "[" + mode + "]" + ansiReset
}

func detectVirtualEnv(dir string, getenv func(string) string) string {
	if v := getenv("VIRTUAL_ENV"); v != "" {
		return filepath.Base(v)
	}
	if c := getenv("CONDA_DEFAULT_ENV"); c != "" && c != "base" {
		return c
	}
	if dir != "" && isDir(filepath.Join(dir, ".venv")) {
		return ".venv"
	}
	if dir != "" && isDir(filepath.Join(dir, "venv")) {
		return "venv"
	}
	return ""
}

func formatContextUsage(cw *contextWindowInfo) string {
	usedPct := 0.0
	if cw != nil && cw.UsedPercentage != nil && !math.IsNaN(*cw.UsedPercentage) && !math.IsInf(*cw.UsedPercentage, 0) {
		usedPct = *cw.UsedPercentage
	}
	color := ansiWhite
	if usedPct >= 90 {
		color = ansiRed
	} else if usedPct >= 60 {
		color = ansiYellow
	}
	return fmt.Sprintf("%s%.1f%% ctx%s", color, usedPct, ansiReset)
}

func formatQuota(quota map[string]*quotaBucket) string {
	if len(quota) == 0 {
		return ""
	}

	var (
		hasW, hasD, hasOther bool
		wMin, dMin, otherMin float64
	)

	for bucketID, b := range quota {
		if b == nil || b.Disabled || b.RemainingFraction == nil {
			continue
		}
		frac := *b.RemainingFraction
		if math.IsNaN(frac) || math.IsInf(frac, 0) {
			continue
		}

		resetSec := -1.0
		if b.ResetInSeconds != nil && !math.IsNaN(*b.ResetInSeconds) {
			resetSec = *b.ResetInSeconds
		}

		switch {
		case reWeeklyBucket.MatchString(bucketID) || resetSec > 86400:
			if !hasW || frac < wMin {
				wMin, hasW = frac, true
			}
		case reDailyBucket.MatchString(bucketID) || (resetSec > 0 && resetSec <= 86400):
			if !hasD || frac < dMin {
				dMin, hasD = frac, true
			}
		default:
			if !hasOther || frac < otherMin {
				otherMin, hasOther = frac, true
			}
		}
	}

	var items []string
	hasMin := false
	minFrac := 0.0

	if hasW {
		items = append(items, fmt.Sprintf("%d%%w", roundPercent(wMin)))
		minFrac, hasMin = wMin, true
	}
	if hasD {
		items = append(items, fmt.Sprintf("%d%%fh", roundPercent(dMin)))
		if !hasMin || dMin < minFrac {
			minFrac, hasMin = dMin, true
		}
	}
	if len(items) == 0 && hasOther {
		items = append(items, fmt.Sprintf("%d%%", roundPercent(otherMin)))
		minFrac, hasMin = otherMin, true
	}

	if len(items) == 0 {
		return ""
	}

	color := ansiGreen
	if minFrac < 0.20 {
		color = ansiRed
	} else if minFrac < 0.50 {
		color = ansiYellow
	}
	return fmt.Sprintf("%susage(%s%s%s)%s", ansiGray, color, strings.Join(items, ", "), ansiGray, ansiReset)
}

func roundPercent(frac float64) int {
	return int(math.Round(frac * 100))
}

func formatModel(model *modelInfo, settings cliSettings) string {
	var modelName, effort string
	if model != nil {
		modelName = firstNonEmpty(model.DisplayName, model.ID)
		effort = model.Effort
	} else if settings.Model != "" {
		modelName = settings.Model
		if m := reModelEffort.FindStringSubmatch(modelName); len(m) >= 2 {
			effort = strings.ToLower(m[1])
		}
	}

	if modelName == "" {
		return ""
	}
	if effort != "" {
		reSuffix := regexp.MustCompile(`(?i)\s+\(` + regexp.QuoteMeta(effort) + `\)$`)
		modelName = reSuffix.ReplaceAllString(modelName, "")
		return ansiMagenta + modelName + ansiGray + "(" + ansiMagenta + effort + ansiGray + ")" + ansiReset
	}
	return ansiMagenta + modelName + ansiReset
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
