package scanruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
)

const (
	receiptJournalFilename = "scan-receipts.json"
	receiptJournalVersion  = 1
	// A journal with a bound receipt carries an obligation that a version 1
	// reader would drop, so it is written as version 2 while it has one.
	boundReceiptJournalVersion = 2

	maxReceipts        = 256
	maxExpiredReceipts = maxReceipts
	receiptRetention   = 15 * time.Minute
)

var ErrReceiptJournalFull = errors.New("scan receipt journal is full")

var (
	installReceiptJournal = os.Rename
	syncReceiptDirectory  = syncDirectory
)

type installedReceiptError struct{ err error }

func (e *installedReceiptError) Error() string { return e.err.Error() }
func (e *installedReceiptError) Unwrap() error { return e.err }

func receiptWasInstalled(err error) bool {
	var installed *installedReceiptError
	return errors.As(err, &installed)
}

type receiptState string

const (
	receiptAccepted receiptState = "accepted"
	receiptTerminal receiptState = "terminal"
	receiptExpired  receiptState = "expired"
)

// scanReceipt is intentionally private and bounded. It records only local
// coordination identity and domain outcomes; it never contains source text,
// paths from scan progress, tool bodies, or credentials.
type scanReceipt struct {
	ID            string       `json:"id"`
	StateID       string       `json:"state_id"`
	Home          string       `json:"home"`
	Scope         Scope        `json:"scope"`
	RoundID       string       `json:"round_id"`
	Observation   uint64       `json:"observation"`
	State         receiptState `json:"state"`
	RoundTerminal bool         `json:"round_terminal"`
	AcceptedAt    time.Time    `json:"accepted_at"`
	TerminalAt    *time.Time   `json:"terminal_at,omitempty"`
	Result        *Result      `json:"result,omitempty"`
	AppOwned      bool         `json:"app_owned,omitempty"`
	// Sweep is the OpenCode history sweep that an accepted request with a
	// usage domain waits for: the first one frozen after its acceptance. Empty
	// means that none was yet. Once set it never changes, and the terminal
	// state clears it. There is one OpenCode slot per home.
	Sweep string `json:"opencode_sweep,omitempty"`
	// Refresh makes the ID a replay generation: see Client.Refresh. It is
	// durable, so that a restarted worker does not take the request for a
	// report, nor one attempt for none.
	Refresh bool `json:"refresh,omitempty"`
}

// awaitsSweep reports an accepted request whose usage waits for OpenCode when
// the round's plan has its slot.
func (r scanReceipt) awaitsSweep() bool {
	return r.State == receiptAccepted && r.Scope != ScopeSession
}

// usageRescan is the usage part of an explicit scan whose caller only waits
// for sessions. Its round scans usage as well, so the usage is a rescan too.
// The receipt has a wait of its own: the caller's still ends with the sessions.
func (r scanReceipt) usageRescan() (scanReceipt, bool) {
	if !r.Refresh || r.Scope != ScopeSession || r.AppOwned {
		return scanReceipt{}, false
	}
	r.ID, r.Scope = r.ID+".usage", ScopeUsage
	return r, true
}

type receiptJournal struct {
	path    string
	entries map[string]scanReceipt
	// unconfirmed is set while nothing proves that the installed document
	// survives a crash: its directory was not synchronized, or another process
	// installed it.
	unconfirmed bool
}

type receiptJournalDocument struct {
	Version int           `json:"version"`
	Entries []scanReceipt `json:"entries"`
}

func openReceiptJournal(stateRoot string) (*receiptJournal, error) {
	journal := &receiptJournal{
		path:    filepath.Join(stateRoot, receiptJournalFilename),
		entries: map[string]scanReceipt{},
	}
	info, err := os.Lstat(journal.path)
	if errors.Is(err, os.ErrNotExist) {
		return journal, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("scan receipt journal is not a regular private file")
	}
	if err = os.Chmod(journal.path, platform.FileMode); err != nil {
		return nil, err
	}
	journal.unconfirmed = true
	contents, err := os.ReadFile(journal.path)
	if err != nil {
		return nil, err
	}
	var document receiptJournalDocument
	if err = json.Unmarshal(contents, &document); err != nil {
		return nil, fmt.Errorf("decode scan receipt journal: %w", err)
	}
	if document.Version != receiptJournalVersion && document.Version != boundReceiptJournalVersion {
		return nil, fmt.Errorf("unsupported scan receipt journal version %d", document.Version)
	}
	for _, receipt := range document.Entries {
		if receipt.ID == "" || receipt.StateID == "" || receipt.RoundID == "" || !receipt.Scope.valid() {
			return nil, errors.New("invalid scan receipt journal entry")
		}
		if receipt.Sweep != "" && (document.Version != boundReceiptJournalVersion || !receipt.awaitsSweep()) {
			return nil, errors.New("invalid scan receipt sweep binding")
		}
		if _, exists := journal.entries[receipt.ID]; exists {
			return nil, errors.New("duplicate scan receipt journal entry")
		}
		journal.entries[receipt.ID] = receipt
	}
	return journal, nil
}

func (j *receiptJournal) get(id string) (scanReceipt, bool) {
	receipt, found := j.entries[id]
	return receipt, found
}

// accept adds the receipts of one request in one replacement of the journal.
func (j *receiptJournal) accept(receipts ...scanReceipt) error {
	before := cloneReceiptEntries(j.entries)
	for _, receipt := range receipts {
		var err error
		if receipt.ID == "" || receipt.StateID == "" || receipt.RoundID == "" || !receipt.Scope.valid() {
			err = errors.New("invalid accepted scan receipt")
		} else if _, exists := j.entries[receipt.ID]; exists {
			err = errors.New("scan receipt already exists")
		} else {
			err = j.makeRoom()
		}
		if err != nil {
			j.entries = before
			return err
		}
		if receipt.AcceptedAt.IsZero() {
			receipt.AcceptedAt = time.Now().UTC()
		}
		receipt.State = receiptAccepted
		j.entries[receipt.ID] = receipt
	}
	if installed, err := j.save(); err != nil {
		if !installed {
			j.entries = before
			return err
		}
		return &installedReceiptError{err: err}
	}
	return nil
}

func (j *receiptJournal) terminal(roundID string, result Result) error {
	return j.terminalResults(roundID, func(string) Result { return result })
}

func (j *receiptJournal) terminalResults(roundID string, result func(string) Result) error {
	before := cloneReceiptEntries(j.entries)
	changed := false
	now := time.Now().UTC()
	for id, receipt := range j.entries {
		if receipt.RoundID != roundID || receipt.RoundTerminal {
			continue
		}
		if receipt.State == receiptAccepted {
			copy := result(id)
			receipt.State = receiptTerminal
			receipt.TerminalAt = &now
			receipt.Result = &copy
			receipt.Sweep = ""
		}
		receipt.RoundTerminal = true
		j.entries[id] = receipt
		changed = true
	}
	if !changed {
		return nil
	}
	if installed, err := j.save(); err != nil {
		if !installed {
			j.entries = before
			return err
		}
		return &installedReceiptError{err: err}
	}
	return nil
}

// terminalReceipt records the result of the round that owns the request. A
// round that handed the request over no longer does.
func (j *receiptJournal) terminalReceipt(id string, result Result) error {
	receipt, found := j.entries[id]
	if !found {
		return errors.New("scan receipt not found")
	}
	if receipt.RoundID != result.RoundID {
		return errors.New("scan receipt belongs to another round")
	}
	if receipt.State == receiptTerminal {
		return j.confirm()
	}
	if receipt.State != receiptAccepted {
		return errors.New("scan receipt cannot become terminal")
	}
	before := cloneReceiptEntries(j.entries)
	now := time.Now().UTC()
	copy := result
	receipt.State = receiptTerminal
	receipt.TerminalAt = &now
	receipt.Result = &copy
	receipt.Sweep = ""
	j.entries[id] = receipt
	if installed, err := j.save(); err != nil {
		if !installed {
			j.entries = before
			return err
		}
		return &installedReceiptError{err: err}
	}
	return nil
}

// amend changes the accepted requests that change selects, all of them in one
// replacement of the journal or none. It writes nothing without one.
func (j *receiptJournal) amend(change func(*scanReceipt) bool) (ids []string, err error) {
	before := cloneReceiptEntries(j.entries)
	for id, receipt := range before {
		if receipt.State == receiptAccepted && change(&receipt) {
			j.entries[id] = receipt
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	sort.Strings(ids)
	if installed, err := j.save(); err != nil {
		if !installed {
			j.entries = before
			return nil, err
		}
		return ids, &installedReceiptError{err: err}
	}
	return ids, nil
}

// recoverable lists the receipts of unfinished rounds, by round in the order
// the rounds were observed: a handed over request keeps its acceptance time
// but belongs to the later round.
func (j *receiptJournal) recoverable() []scanReceipt {
	ret := make([]scanReceipt, 0)
	for _, receipt := range j.entries {
		if !receipt.RoundTerminal {
			ret = append(ret, receipt)
		}
	}
	sort.Slice(ret, func(i, k int) bool {
		if ret[i].Observation != ret[k].Observation {
			return ret[i].Observation < ret[k].Observation
		}
		if !ret[i].AcceptedAt.Equal(ret[k].AcceptedAt) {
			return ret[i].AcceptedAt.Before(ret[k].AcceptedAt)
		}
		return ret[i].ID < ret[k].ID
	})
	return ret
}

func cloneReceiptEntries(entries map[string]scanReceipt) map[string]scanReceipt {
	copy := make(map[string]scanReceipt, len(entries))
	for id, receipt := range entries {
		copy[id] = receipt
	}
	return copy
}

func (j *receiptJournal) activeCount() int {
	count := 0
	for _, receipt := range j.entries {
		if receipt.State != receiptExpired {
			count++
		}
	}
	return count
}

func (j *receiptJournal) expire(id string) {
	receipt := j.entries[id]
	receipt.State = receiptExpired
	receipt.TerminalAt = nil
	receipt.Result = nil
	j.entries[id] = receipt
}

func (j *receiptJournal) trimExpired() {
	expired := make([]scanReceipt, 0)
	for _, receipt := range j.entries {
		if receipt.State == receiptExpired {
			expired = append(expired, receipt)
		}
	}
	sort.Slice(expired, func(i, k int) bool {
		if !expired[i].AcceptedAt.Equal(expired[k].AcceptedAt) {
			return expired[i].AcceptedAt.Before(expired[k].AcceptedAt)
		}
		return expired[i].ID < expired[k].ID
	})
	for len(expired) > maxExpiredReceipts {
		delete(j.entries, expired[0].ID)
		expired = expired[1:]
	}
}

func (j *receiptJournal) makeRoom() error {
	if j.activeCount() < maxReceipts {
		return nil
	}
	terminal := make([]scanReceipt, 0)
	for _, receipt := range j.entries {
		if receipt.State == receiptTerminal && receipt.RoundTerminal {
			terminal = append(terminal, receipt)
		}
	}
	sort.Slice(terminal, func(i, k int) bool {
		if !terminal[i].AcceptedAt.Equal(terminal[k].AcceptedAt) {
			return terminal[i].AcceptedAt.Before(terminal[k].AcceptedAt)
		}
		return terminal[i].ID < terminal[k].ID
	})
	if len(terminal) == 0 {
		return ErrReceiptJournalFull
	}
	j.expire(terminal[0].ID)
	j.trimExpired()
	return nil
}

func (j *receiptJournal) prune(now time.Time) error {
	before := cloneReceiptEntries(j.entries)
	changed := false
	for id, receipt := range j.entries {
		if receipt.State != receiptTerminal || !receipt.RoundTerminal || receipt.TerminalAt == nil || now.Sub(*receipt.TerminalAt) <= receiptRetention {
			continue
		}
		j.expire(id)
		changed = true
	}
	if !changed {
		return nil
	}
	j.trimExpired()
	if installed, err := j.save(); err != nil {
		if !installed {
			j.entries = before
			return err
		}
		return &installedReceiptError{err: err}
	}
	return nil
}

// confirm makes the installed document durable if that is not proven yet, by
// installing it once more.
func (j *receiptJournal) confirm() error {
	if !j.unconfirmed {
		return nil
	}
	_, err := j.save()
	return err
}

// save reports whether the replacement document was installed. An error after
// rename means durability is uncertain, but memory must continue to describe
// the document that live readers and a restarted worker can already observe.
func (j *receiptJournal) save() (bool, error) {
	entries := make([]scanReceipt, 0, len(j.entries))
	for _, receipt := range j.entries {
		entries = append(entries, receipt)
	}
	sort.Slice(entries, func(i, k int) bool {
		if !entries[i].AcceptedAt.Equal(entries[k].AcceptedAt) {
			return entries[i].AcceptedAt.Before(entries[k].AcceptedAt)
		}
		return entries[i].ID < entries[k].ID
	})
	version := receiptJournalVersion
	if slices.ContainsFunc(entries, func(receipt scanReceipt) bool { return receipt.Sweep != "" }) {
		version = boundReceiptJournalVersion
	}
	contents, err := json.Marshal(receiptJournalDocument{Version: version, Entries: entries})
	if err != nil {
		return false, err
	}
	temporary, err := os.CreateTemp(filepath.Dir(j.path), ".scan-receipts-*")
	if err != nil {
		return false, err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err = temporary.Chmod(platform.FileMode); err != nil {
		_ = temporary.Close()
		return false, err
	}
	if _, err = temporary.Write(append(contents, '\n')); err != nil {
		_ = temporary.Close()
		return false, err
	}
	if err = temporary.Sync(); err != nil {
		_ = temporary.Close()
		return false, err
	}
	if err = temporary.Close(); err != nil {
		return false, err
	}
	if err = installReceiptJournal(temporaryPath, j.path); err != nil {
		return false, err
	}
	j.unconfirmed = true
	if err = syncReceiptDirectory(filepath.Dir(j.path)); err != nil {
		return true, err
	}
	if err = os.Chmod(j.path, platform.FileMode); err != nil {
		return true, err
	}
	j.unconfirmed = false
	return true, nil
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
