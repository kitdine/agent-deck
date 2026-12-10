// Package watch coordinates foreground incremental scans.
package watch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

const EventSchemaVersion = 1

type Event struct {
	SchemaVersion int       `json:"schema_version"`
	Type          string    `json:"type"`
	Domain        string    `json:"domain"`
	GeneratedAt   time.Time `json:"generated_at"`
	Changes       int       `json:"changes"`
	Skipped       bool      `json:"skipped"`
	Reason        string    `json:"reason,omitempty"`
}

type Source struct {
	Domain              string
	Snapshot            func(context.Context) (string, error)
	Scan                func(context.Context) (int, error)
	PostScanFingerprint func(context.Context, string) (string, error)
}

type LockFunc func(context.Context) (release func() error, err error)

type Service struct {
	StateRoot           string
	Sources             SourceSet
	Lock                LockFunc
	Now                 func() time.Time
	InitialFingerprints map[string]string
	PersistFingerprint  func(context.Context, string, string) error

	fingerprints map[string]string
}

type SourceSet []Source

func (s *Service) Poll(ctx context.Context) ([]Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.StateRoot != "" {
		if err := platform.RevalidateOwnership(s.StateRoot); err != nil {
			return nil, err
		}
	}
	if s.fingerprints == nil {
		s.fingerprints = make(map[string]string)
		for domain, fingerprint := range s.InitialFingerprints {
			s.fingerprints[domain] = fingerprint
		}
	}
	type changedSource struct {
		source      Source
		fingerprint string
	}
	changed := make([]changedSource, 0, len(s.Sources))
	for _, source := range s.Sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fingerprint, err := source.Snapshot(ctx)
		if err != nil {
			return nil, fmt.Errorf("snapshot %s: %w", source.Domain, err)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if previous, ok := s.fingerprints[source.Domain]; !ok || previous != fingerprint {
			changed = append(changed, changedSource{source: source, fingerprint: fingerprint})
		}
	}
	if len(changed) == 0 {
		return []Event{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, err := s.Lock(ctx)
	if errors.Is(err, store.ErrStateBusy) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return []Event{s.event("scan_skipped", "all", 0, true, store.ErrStateBusy.Code)}, nil
	}
	if err != nil {
		return nil, err
	}

	events := make([]Event, 0, len(changed))
	for _, item := range changed {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, releaseWithError(release, ctxErr)
		}
		changes, err := item.source.Scan(ctx)
		reason := ""
		if ingest.IsSourceReadError(err) && !ingest.NeedsRetry(err) && !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
			// Scanning the same generations again cannot read them.
			reason, err = "source_unreadable", nil
		}
		if errors.Is(err, store.ErrTelemetrySourceIdentityPending) || ingest.IsSourceReadError(err) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, releaseWithError(release, ctxErr)
			}
			// Some domain work committed, but completion is deferred. Nothing
			// stays acknowledged, so the next poll retries it even when the
			// sources return to the state seen before.
			delete(s.fingerprints, item.source.Domain)
			code := "source_identity_pending"
			if ingest.IsSourceReadError(err) {
				code = "source_unreadable"
			}
			events = append(events, s.event("scan_pending", item.source.Domain, changes, false, code))
			continue
		}
		if err != nil {
			return nil, releaseWithError(release, fmt.Errorf("scan %s: %w", item.source.Domain, err))
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, releaseWithError(release, ctxErr)
		}
		fingerprint := item.fingerprint
		if item.source.PostScanFingerprint != nil {
			fingerprint, err = item.source.PostScanFingerprint(ctx, item.fingerprint)
			if err != nil {
				return nil, releaseWithError(release, fmt.Errorf("refresh %s fingerprint: %w", item.source.Domain, err))
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, releaseWithError(release, ctxErr)
			}
		}
		if s.PersistFingerprint != nil {
			if err = s.PersistFingerprint(ctx, item.source.Domain, fingerprint); err != nil {
				return nil, releaseWithError(release, fmt.Errorf("persist scan fingerprint: %w", err))
			}
		}
		s.fingerprints[item.source.Domain] = fingerprint
		events = append(events, s.event("scan_completed", item.source.Domain, changes, false, reason))
	}
	if err = release(); err != nil {
		return nil, fmt.Errorf("release scan lock: %w", err)
	}
	return events, nil
}

func (s *Service) Run(ctx context.Context, interval time.Duration, emit func(Event) error) error {
	if interval <= 0 {
		interval = time.Minute
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		events, err := s.Poll(ctx)
		if err != nil {
			if isCancellationOnly(ctx, err) {
				return nil
			}
			return err
		}
		for _, event := range events {
			if err = emit(event); err != nil {
				return err
			}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func releaseWithError(release func() error, err error) error {
	if releaseErr := release(); releaseErr != nil {
		return errors.Join(err, fmt.Errorf("release scan lock: %w", releaseErr))
	}
	return err
}

func isCancellationOnly(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() == nil {
		return false
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		errs := multi.Unwrap()
		if len(errs) == 0 {
			return false
		}
		for _, sub := range errs {
			if !isCancellationOnly(ctx, sub) {
				return false
			}
		}
		return true
	}
	if single, ok := err.(interface{ Unwrap() error }); ok {
		return isCancellationOnly(ctx, single.Unwrap())
	}
	return err == ctx.Err()
}

func (s *Service) event(kind, domain string, changes int, skipped bool, reason string) Event {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return Event{SchemaVersion: EventSchemaVersion, Type: kind, Domain: domain, GeneratedAt: now().UTC(), Changes: changes, Skipped: skipped, Reason: reason}
}

// FingerprintRoots hashes source metadata without reading source contents.
// Missing roots are represented consistently and are not errors.
func FingerprintRoots(roots ...string) (string, error) {
	records := make([]string, 0)
	for _, root := range roots {
		root = filepath.Clean(root)
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			records = append(records, strings.Join([]string{root, relative, fmt.Sprint(info.Mode()), fmt.Sprint(info.Size()), fmt.Sprint(info.ModTime().UnixNano())}, "\x00"))
			// WalkDir intentionally does not follow links.  For extension roots we
			// still need a linked skill's target changes to trigger a scan, while
			// avoiding recursive link traversal and cycles.
			if entry.Type()&fs.ModeSymlink != 0 {
				target, linkErr := filepath.EvalSymlinks(path)
				if linkErr != nil {
					records = append(records, root+"\x00"+relative+"\x00broken-link")
					return nil
				}
				linkErr = filepath.WalkDir(target, func(targetPath string, targetEntry fs.DirEntry, targetWalkErr error) error {
					if targetWalkErr != nil {
						return targetWalkErr
					}
					targetInfo, infoErr := targetEntry.Info()
					if infoErr != nil {
						return infoErr
					}
					targetRelative, relErr := filepath.Rel(target, targetPath)
					if relErr != nil {
						return relErr
					}
					records = append(records, strings.Join([]string{root, relative, "target", targetRelative, fmt.Sprint(targetInfo.Mode()), fmt.Sprint(targetInfo.Size()), fmt.Sprint(targetInfo.ModTime().UnixNano())}, "\x00"))
					return nil
				})
				if linkErr != nil {
					return linkErr
				}
			}
			return nil
		})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if errors.Is(err, os.ErrNotExist) {
			records = append(records, root+"\x00missing")
		}
	}
	sort.Strings(records)
	digest := sha256.Sum256([]byte(strings.Join(records, "\n")))
	return hex.EncodeToString(digest[:]), nil
}

// AntigravityFingerprint observes native and T3 ACP source files and the
// existence of allowed directory ancestors. It detects roots created after
// watch starts and excludes unrelated changes inside .gemini, .t3, and the
// conversation trees.
func AntigravityFingerprint(ctx context.Context, home string) (string, error) {
	paths, err := platform.NewAntigravityPaths(home)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	roots := paths.Roots()
	pending := []string{filepath.Dir(roots[0])}
	hash := sha256.New()
	for _, root := range roots {
		pending = append(pending, root, filepath.Join(root, "brain"))
	}
	pending = append(pending, filepath.Join(roots[0], "cache"))
	sawPath := false
	observe := func(path string) *os.File {
		file, err := paths.Open(path)
		if !errors.Is(err, os.ErrNotExist) {
			sawPath = true
			_, _ = fmt.Fprintf(hash, "%s\x00%t\n", path, err == nil)
		}
		return file
	}
	fileFingerprint := func(path string) {
		f := observe(path)
		if f == nil {
			return
		}
		defer f.Close()
		if info, err := f.Stat(); err == nil {
			identity, changed, _ := ingest.FileGeneration(info)
			_, _ = fmt.Fprintf(hash, "%s\x00%d\x00%d\x00%d\n", identity, changed, info.Size(), info.ModTime().UnixNano())
		}
	}
	for _, dir := range pending {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		f := observe(dir)
		if f == nil {
			continue
		}
		ids := []string{}
		if filepath.Base(dir) == "brain" {
			ids, err = f.Readdirnames(-1)
		}
		_ = f.Close()
		if err != nil {
			return "", err
		}
		sort.Strings(ids)
		for _, id := range ids {
			if !platform.AntigravityConversationID(id) {
				continue
			}
			brain := dir
			logs := filepath.Join(brain, id, ".system_generated", "logs")
			for _, path := range []string{filepath.Join(brain, id), filepath.Dir(logs), logs} {
				if f := observe(path); f != nil {
					_ = f.Close()
				}
			}
			fileFingerprint(filepath.Join(logs, platform.AntigravityPrimaryLog))
			fileFingerprint(filepath.Join(logs, platform.AntigravityFullLog))
		}
	}
	for _, root := range roots {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			fileFingerprint(filepath.Join(root, platform.AntigravitySummaryDB+suffix))
		}
	}
	fileFingerprint(filepath.Join(roots[0], "settings.json"))
	fileFingerprint(filepath.Join(roots[0], "cache", "onboarding.json"))

	if err := ctx.Err(); err != nil {
		return "", err
	}
	enum := paths.EnumerateRoots()
	var acpRoots []platform.AntigravitySourceRoot
	for _, root := range enum.Roots {
		if root.ACP {
			acpRoots = append(acpRoots, root)
		}
	}
	if enum.ContainerPresent || len(enum.Issues) > 0 || len(acpRoots) > 0 {
		sawPath = true
		_, _ = fmt.Fprintf(hash, "acp-enum\x00%t\x00%t\x00%d\x00%s\n", enum.ContainerPresent, enum.Truncated, enum.EligibleEntries, enum.Digest)
		observeACP := func(path, key string) *os.File {
			file, openErr := paths.Open(path)
			if !errors.Is(openErr, os.ErrNotExist) {
				_, _ = fmt.Fprintf(hash, "acp\x00%s\x00%t\n", key, openErr == nil)
			}
			return file
		}
		fileFingerprintACP := func(path, key string) {
			f := observeACP(path, key)
			if f == nil {
				return
			}
			defer f.Close()
			if info, statErr := f.Stat(); statErr == nil {
				identity, changed, _ := ingest.FileGeneration(info)
				_, _ = fmt.Fprintf(hash, "%s\x00%d\x00%d\x00%d\n", identity, changed, info.Size(), info.ModTime().UnixNano())
			} else {
				_, _ = fmt.Fprintf(hash, "acp-stat-err\x00%s\n", key)
			}
		}
		for _, root := range acpRoots {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			// Renaming an instance can preserve its identity and file
			// generations. Hash its position within the fixed ACP layout
			// so watch re-observes an inventory that still uses the old path.
			instance := filepath.Base(filepath.Dir(root.Path))
			_, _ = fmt.Fprintf(hash, "acp-location\x00%s\n", instance)
			if f := observeACP(root.Path, root.RecordKey); f != nil {
				_ = f.Close()
			}
			brain := filepath.Join(root.Path, "brain")
			if f := observeACP(brain, root.RecordKey+"/brain"); f != nil {
				ids, readErr := f.Readdirnames(-1)
				_ = f.Close()
				if readErr != nil {
					_, _ = fmt.Fprintf(hash, "acp-brain-err\x00%s\x00%t\n", root.RecordKey, errors.Is(readErr, os.ErrPermission))
				} else {
					sort.Strings(ids)
					for _, id := range ids {
						if err := ctx.Err(); err != nil {
							return "", err
						}
						if !platform.AntigravityConversationID(id) {
							continue
						}
						logs := filepath.Join(brain, id, ".system_generated", "logs")
						convKey := root.RecordKey + "/brain/" + id
						for _, item := range []struct {
							path string
							key  string
						}{
							{filepath.Join(brain, id), convKey},
							{filepath.Dir(logs), convKey + "/.system_generated"},
							{logs, convKey + "/.system_generated/logs"},
						} {
							if df := observeACP(item.path, item.key); df != nil {
								_ = df.Close()
							}
						}
						fileFingerprintACP(filepath.Join(logs, platform.AntigravityPrimaryLog), convKey+"/.system_generated/logs/"+platform.AntigravityPrimaryLog)
						fileFingerprintACP(filepath.Join(logs, platform.AntigravityFullLog), convKey+"/.system_generated/logs/"+platform.AntigravityFullLog)
					}
				}
			}
			for _, suffix := range []string{"", "-wal", "-shm"} {
				fileFingerprintACP(filepath.Join(root.Path, platform.AntigravitySummaryDB+suffix), root.RecordKey+"/"+platform.AntigravitySummaryDB+suffix)
			}
		}
	}

	if !sawPath {
		return "", nil
	}
	return ":antigravity:" + hex.EncodeToString(hash.Sum(nil)), nil
}
