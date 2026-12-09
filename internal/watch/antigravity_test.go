package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func TestAntigravityWatchBoundedPaths(t *testing.T) {
	home := t.TempDir()
	roots := fixture.Roots(t, home)
	snapshot := func() string {
		t.Helper()
		fingerprint, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatal(err)
		}
		return fingerprint
	}
	previous := snapshot()
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{
		filepath.Join(roots[0], "settings.json"),
		filepath.Join(roots[0], "cache", "onboarding.json"),
		filepath.Join(roots[1], platform.AntigravitySummaryDB+"-shm"),
		filepath.Join(roots[2], platform.AntigravitySummaryDB+"-wal"),
		platform.AntigravityLogPath(roots[1], "watch", platform.AntigravityPrimaryLog),
		platform.AntigravityLogPath(roots[1], "watch", platform.AntigravityFullLog),
	} {
		write(path)
		next := snapshot()
		if previous == next {
			t.Fatalf("missed %s", path)
		}
		previous = next
	}
	for _, path := range []string{
		filepath.Join(filepath.Dir(roots[0]), "oauth_creds.json"),
		filepath.Join(roots[1], "settings.json"),
		filepath.Join(roots[2], "conversations", "watch.db"),
		platform.AntigravityLogPath(roots[1], "watch", "tool_payload.log"),
	} {
		write(path)
		if actual := snapshot(); previous != actual {
			t.Fatalf("observed an unlisted file %s", path)
		}
	}
}

func TestAntigravityWatchACPFingerprintChangesAndExclusions(t *testing.T) {
	home := t.TempDir()
	snapshot := func() string {
		t.Helper()
		fp, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatalf("AntigravityFingerprint error = %v", err)
		}
		return fp
	}

	// Absent container and absent native roots yields empty fingerprint as before.
	if got := snapshot(); got != "" {
		t.Fatalf("empty home fingerprint = %q, want empty", got)
	}

	// With only native roots and no ACP container, fingerprint matches pre-ACP behavior.
	nativeRoots := fixture.Roots(t, home)
	nativeLog := platform.AntigravityLogPath(nativeRoots[0], "native-sess", platform.AntigravityPrimaryLog)
	if err := os.MkdirAll(filepath.Dir(nativeLog), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nativeLog, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nativeOnly := snapshot()
	if nativeOnly == "" {
		t.Fatal("native-only fingerprint is empty")
	}

	// Creating .t3/userdata/providers without antigravity container leaves fingerprint unchanged.
	providersDir := filepath.Join(home, ".t3", "userdata", "providers")
	if err := os.MkdirAll(providersDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(); got != nativeOnly {
		t.Fatalf("fingerprint changed before ACP container existed: got %q, want %q", got, nativeOnly)
	}

	container := filepath.Join(providersDir, "antigravity")
	instName := "fixture-inst-alpha-01"
	instDir := filepath.Join(container, instName)
	acpRoot := filepath.Join(instDir, platform.AntigravityACPRootName)

	// New instance appears.
	if err := os.MkdirAll(acpRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	previous := snapshot()
	if previous == nativeOnly {
		t.Fatal("fingerprint did not change when ACP instance appeared")
	}
	if strings.Contains(previous, instName) {
		t.Fatalf("fingerprint leaked instance name %q", instName)
	}

	// New session directory layers appear.
	sessionDir := filepath.Join(acpRoot, "brain", "acp-session-01")
	sysGenDir := filepath.Join(sessionDir, ".system_generated")
	logsDir := filepath.Join(sysGenDir, "logs")
	for _, dir := range []string{sessionDir, sysGenDir, logsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		next := snapshot()
		if next == previous {
			t.Fatalf("fingerprint did not change when creating %s", dir)
		}
		previous = next
	}

	writeFile := func(path string, content []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// ACP summary DB, sidecars, and both log files trigger fingerprint changes.
	for _, path := range []string{
		filepath.Join(acpRoot, platform.AntigravitySummaryDB),
		filepath.Join(acpRoot, platform.AntigravitySummaryDB+"-wal"),
		filepath.Join(acpRoot, platform.AntigravitySummaryDB+"-shm"),
		filepath.Join(logsDir, platform.AntigravityPrimaryLog),
		filepath.Join(logsDir, platform.AntigravityFullLog),
	} {
		writeFile(path, []byte("initial\n"))
		next := snapshot()
		if next == previous {
			t.Fatalf("fingerprint missed creation of %s", path)
		}
		previous = next
	}

	// Appending to ACP primary log changes fingerprint.
	primaryLog := filepath.Join(logsDir, platform.AntigravityPrimaryLog)
	f, err := os.OpenFile(primaryLog, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("appended-line\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	nextTime := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(primaryLog, nextTime, nextTime)
	afterAppend := snapshot()
	if afterAppend == previous {
		t.Fatal("fingerprint missed append to ACP primary log")
	}
	previous = afterAppend

	// Second ACP instance appears.
	secondRoot := filepath.Join(container, "fixture-inst-beta-02", platform.AntigravityACPRootName)
	if err := os.MkdirAll(secondRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	afterSecond := snapshot()
	if afterSecond == previous {
		t.Fatal("fingerprint missed second ACP instance")
	}
	previous = afterSecond

	// Unlisted paths inside ACP root, instance dir, and ~/.t3 must not affect fingerprint.
	for _, path := range []string{
		filepath.Join(acpRoot, "settings.json"),
		filepath.Join(acpRoot, "cache", "onboarding.json"),
		filepath.Join(acpRoot, "cache", "acp-auth-state.json"),
		filepath.Join(acpRoot, "log", "agent.log"),
		filepath.Join(acpRoot, "conversations", "acp-session-01.db"),
		filepath.Join(acpRoot, "conversations", "acp-session-01.db-wal"),
		filepath.Join(acpRoot, "installation_id"),
		filepath.Join(instDir, "t3-runtime-modes.json"),
		filepath.Join(instDir, "AGENTS.md"),
		filepath.Join(home, ".t3", "userdata", "unrelated.json"),
	} {
		writeFile(path, []byte("ignored-payload"))
		if got := snapshot(); got != previous {
			t.Fatalf("fingerprint observed unlisted ACP path %s", path)
		}
	}
}

func TestAntigravityWatchACPErrorsFoldedIntoFingerprintAndRecovery(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod 0000 does not deny root")
	}
	home := t.TempDir()
	container := filepath.Join(home, ".t3", "userdata", "providers", "antigravity")
	instName := "fixture-priv-inst-99"
	instDir := filepath.Join(container, instName)
	acpRoot := filepath.Join(instDir, platform.AntigravityACPRootName)
	brainDir := filepath.Join(acpRoot, "brain")
	if err := os.MkdirAll(brainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(container, 0o700)
		_ = os.Chmod(instDir, 0o700)
		_ = os.Chmod(acpRoot, 0o700)
		_ = os.Chmod(brainDir, 0o700)
	})

	snapshotNoErr := func(label string) string {
		t.Helper()
		fp, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			if strings.Contains(err.Error(), instName) {
				t.Fatalf("%s: error leaked instance name %q: %v", label, instName, err)
			}
			t.Fatalf("%s: expected nil error for ACP failure, got %v", label, err)
		}
		if fp == "" {
			t.Fatalf("%s: expected non-empty fingerprint", label)
		}
		if strings.Contains(fp, instName) {
			t.Fatalf("%s: fingerprint leaked instance name %q", label, instName)
		}
		return fp
	}

	// 1. Unreadable brain/ directory.
	if err := os.Chmod(brainDir, 0o000); err != nil {
		t.Fatal(err)
	}
	brainErr1 := snapshotNoErr("unreadable brain (1)")
	brainErr2 := snapshotNoErr("unreadable brain (2)")
	if brainErr1 != brainErr2 {
		t.Fatalf("unreadable brain fingerprint unstable: %q != %q", brainErr1, brainErr2)
	}
	if err := os.Chmod(brainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	brainRecovered := snapshotNoErr("recovered brain")
	if brainRecovered == brainErr1 {
		t.Fatal("fingerprint did not change when brain/ became readable")
	}

	// 2. Unreadable antigravity-acp directory.
	if err := os.Chmod(acpRoot, 0o000); err != nil {
		t.Fatal(err)
	}
	rootErr1 := snapshotNoErr("unreadable acp root (1)")
	rootErr2 := snapshotNoErr("unreadable acp root (2)")
	if rootErr1 != rootErr2 {
		t.Fatalf("unreadable acp root fingerprint unstable: %q != %q", rootErr1, rootErr2)
	}
	if err := os.Chmod(acpRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	rootRecovered := snapshotNoErr("recovered acp root")
	if rootRecovered == rootErr1 {
		t.Fatal("fingerprint did not change when antigravity-acp became readable")
	}

	// 3. Unreadable instance directory.
	if err := os.Chmod(instDir, 0o000); err != nil {
		t.Fatal(err)
	}
	instErr1 := snapshotNoErr("unreadable instance (1)")
	instErr2 := snapshotNoErr("unreadable instance (2)")
	if instErr1 != instErr2 {
		t.Fatalf("unreadable instance fingerprint unstable: %q != %q", instErr1, instErr2)
	}
	if err := os.Chmod(instDir, 0o700); err != nil {
		t.Fatal(err)
	}
	instRecovered := snapshotNoErr("recovered instance")
	if instRecovered == instErr1 {
		t.Fatal("fingerprint did not change when instance became readable")
	}
}

func TestAntigravityWatchACPEnumDigestDistinguishesIssueCategory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod 0000 does not deny root")
	}
	home := t.TempDir()
	container := filepath.Join(home, ".t3", "userdata", "providers", "antigravity")
	instName := "fixture-digest-inst-01"
	instPath := filepath.Join(container, instName)
	if err := os.MkdirAll(instPath, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(instPath, 0o700)
	})

	// State 1: unreadable instance directory (permission issue, 0 ACP roots, 1 eligible entry).
	if err := os.Chmod(instPath, 0o000); err != nil {
		t.Fatal(err)
	}
	fpPerm, err := AntigravityFingerprint(t.Context(), home)
	if err != nil {
		t.Fatalf("permission issue fingerprint error = %v", err)
	}
	if fpPerm == "" {
		t.Fatal("permission issue fingerprint is empty")
	}
	if strings.Contains(fpPerm, instName) {
		t.Fatalf("permission issue fingerprint leaked instance name %q", instName)
	}

	// State 2: replace the same instance name with a symlink (symlink issue, still 0 ACP roots, 1 eligible entry).
	if err := os.Chmod(instPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(instPath); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "symlink-target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, instPath); err != nil {
		t.Fatal(err)
	}
	fpSymlink, err := AntigravityFingerprint(t.Context(), home)
	if err != nil {
		t.Fatalf("symlink issue fingerprint error = %v", err)
	}
	if fpSymlink == "" {
		t.Fatal("symlink issue fingerprint is empty")
	}
	if strings.Contains(fpSymlink, instName) {
		t.Fatalf("symlink issue fingerprint leaked instance name %q", instName)
	}
	if fpPerm == fpSymlink {
		t.Fatalf("fingerprint did not change when instance issue category changed from permission to symlink: %q", fpPerm)
	}
}

func TestAntigravityWatchACPLimitsChangeFingerprint(t *testing.T) {
	t.Run("root limit 64 to 65", func(t *testing.T) {
		home := t.TempDir()
		container := filepath.Join(home, ".t3", "userdata", "providers", "antigravity")
		for i := range platform.AntigravityACPMaxRoots {
			dir := filepath.Join(container, fmt.Sprintf("inst-%03d", i), platform.AntigravityACPRootName)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		atLimit, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatalf("at root limit: %v", err)
		}
		overDir := filepath.Join(container, fmt.Sprintf("inst-%03d", platform.AntigravityACPMaxRoots), platform.AntigravityACPRootName)
		if err := os.MkdirAll(overDir, 0o700); err != nil {
			t.Fatal(err)
		}
		overLimit1, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatalf("over root limit (1): %v", err)
		}
		overLimit2, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatalf("over root limit (2): %v", err)
		}
		if overLimit1 == atLimit {
			t.Fatal("fingerprint did not change when crossing ACP root limit")
		}
		if overLimit1 != overLimit2 {
			t.Fatalf("over root limit fingerprint unstable: %q != %q", overLimit1, overLimit2)
		}
	})

	t.Run("entry limit 256 to 257", func(t *testing.T) {
		home := t.TempDir()
		container := filepath.Join(home, ".t3", "userdata", "providers", "antigravity")
		if err := os.MkdirAll(container, 0o700); err != nil {
			t.Fatal(err)
		}
		for i := range platform.AntigravityACPMaxEntries {
			p := filepath.Join(container, fmt.Sprintf("entry-%03d", i))
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		atLimit, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatalf("at entry limit: %v", err)
		}
		if err := os.WriteFile(filepath.Join(container, fmt.Sprintf("entry-%03d", platform.AntigravityACPMaxEntries)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		overLimit1, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatalf("over entry limit (1): %v", err)
		}
		overLimit2, err := AntigravityFingerprint(t.Context(), home)
		if err != nil {
			t.Fatalf("over entry limit (2): %v", err)
		}
		if overLimit1 == atLimit {
			t.Fatal("fingerprint did not change when crossing ACP entry limit")
		}
		if overLimit1 != overLimit2 {
			t.Fatalf("over entry limit fingerprint unstable: %q != %q", overLimit1, overLimit2)
		}
	})
}

func TestAntigravityWatchACPPathShapesPairedWithSwift(t *testing.T) {
	home := "/private/tmp/fixture-home"
	container := home + "/.t3/userdata/providers/antigravity"
	inst := container + "/fixture-inst_01.a"
	root := inst + "/antigravity-acp"

	for _, dirPath := range []string{
		container,
		inst,
		root,
		root + "/brain",
		root + "/brain/session-1",
		root + "/brain/session-1/.system_generated",
		root + "/brain/session-1/.system_generated/logs",
		container + "/" + strings.Repeat("a", 128),
	} {
		dir, ok := platform.AntigravityPathKind(home, dirPath)
		if !ok || !dir {
			t.Errorf("AntigravityPathKind(%q) = (dir=%t, ok=%t), want (true, true)", dirPath, dir, ok)
		}
	}

	for _, filePath := range []string{
		root + "/conversation_summaries.db",
		root + "/conversation_summaries.db-wal",
		root + "/conversation_summaries.db-shm",
		root + "/brain/session-1/.system_generated/logs/transcript.jsonl",
		root + "/brain/session-1/.system_generated/logs/transcript_full.jsonl",
	} {
		dir, ok := platform.AntigravityPathKind(home, filePath)
		if !ok || dir {
			t.Errorf("AntigravityPathKind(%q) = (dir=%t, ok=%t), want (false, true)", filePath, dir, ok)
		}
	}

	longName := strings.Repeat("a", 129)
	for _, rejected := range []string{
		home + "/.t3",
		home + "/.t3/userdata",
		home + "/.t3/userdata/providers",
		root + "/settings.json",
		root + "/cache",
		root + "/cache/onboarding.json",
		root + "/conversations/session-1.db",
		root + "/log/agent.log",
		root + "/trace.jsonl",
		root + "/conversation_summaries.db-journal",
		root + "/brain/session-1/transcript.jsonl",
		root + "/brain/a\\b/.system_generated/logs/transcript.jsonl",
		inst + "/t3-runtime-modes.json",
		inst + "/other-root/conversation_summaries.db",
		container + "/.hidden/antigravity-acp/conversation_summaries.db",
		container + "/.agentdeck-acp/antigravity-acp",
		container + "/bad name/antigravity-acp/conversation_summaries.db",
		container + "/fixture@inst/antigravity-acp/conversation_summaries.db",
		container + "/fixture[inst/antigravity-acp/conversation_summaries.db",
		container + "/fixture:inst/antigravity-acp/conversation_summaries.db",
		container + "/fixture`inst/antigravity-acp/conversation_summaries.db",
		container + "/fixture{inst/antigravity-acp/conversation_summaries.db",
		container + "/fixture,inst/antigravity-acp/conversation_summaries.db",
		container + "/fixtureéinst/antigravity-acp/conversation_summaries.db",
		container + "/fixture/inst/antigravity-acp/conversation_summaries.db",
		container + "/" + longName + "/antigravity-acp/conversation_summaries.db",
		home + "-other/.t3/userdata/providers/antigravity/fixture-inst/antigravity-acp/conversation_summaries.db",
	} {
		if _, ok := platform.AntigravityPathKind(home, rejected); ok {
			t.Errorf("AntigravityPathKind(%q) allowed, want rejected", rejected)
		}
	}

	// Direct instance-name boundary checks paired with Swift isAntigravityACPInstanceName
	// (including 0x2F '/' directly as a name, which cannot appear inside a single path component).
	if !platform.AntigravityACPInstanceName(strings.Repeat("a", 128)) {
		t.Error("AntigravityACPInstanceName rejected 128-byte valid name")
	}
	for _, badName := range []string{
		"",
		".hidden",
		"bad name",
		"fixture@inst",
		"fixture[inst",
		"fixture:inst",
		"fixture`inst",
		"fixture{inst",
		"fixture,inst",
		"fixture/inst",
		"/",
		"fixtureéinst",
		longName,
	} {
		if platform.AntigravityACPInstanceName(badName) {
			t.Errorf("AntigravityACPInstanceName(%q) = true, want false", badName)
		}
	}
}
