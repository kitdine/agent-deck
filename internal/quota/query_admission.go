package quota

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

// RefreshQueryBusy is a transient refresh gate, never a stored quota failure.
const RefreshQueryBusy Reason = "busy"

const quotaQueryPoll = 25 * time.Millisecond

var quotaQueryClients = [...]Client{ClientCodex, ClientClaude, ClientAntigravity}
var errQuotaQueryMarker = errors.New("quota query marker unavailable")
var errQuotaQueryInFlight = fmt.Errorf("quota query in flight: %w", store.ErrStateBusy)
var localQuotaQueries sync.Map

type quotaQueryFile struct{ device, inode uint64 }

type queryAdmissionKey struct{}

// queryAdmission holds what one refresh request learned about the clients it
// may query. An exclusion lasts for the whole request, and so does a refusal:
// a refused client is not queried, but its local state is still brought up to
// date.
type queryAdmission struct {
	root     *RefreshCore
	busy     Reason
	arrival  map[Client]uint64
	excluded map[Client]Reason
	refused  map[Client]Reason
	conflict bool
}

// check excludes a client whose query is running, or has run since the request
// arrived. The count catches a query that began and ended between two checks.
func (a *queryAdmission) check(client Client) error {
	started, inFlight, err := a.root.queryStatus(client)
	if err != nil {
		return err
	}
	first, checked := a.arrival[client]
	if inFlight || checked && first != started {
		a.excluded[client], a.conflict = a.busy, true
	} else if !checked {
		a.arrival[client] = started
	}
	return nil
}

func (a *queryAdmission) skips(client Client) bool {
	_, skip := a.excluded[client]
	return skip
}

// recheck runs under the write lock, where no other query can start. What
// changed while the request waited for that lock ends its right to query.
func (a *queryAdmission) recheck(ctx context.Context, before map[Client]Generation) error {
	if len(a.arrival) == 0 {
		return nil
	}
	after, err := a.root.queryGenerations(ctx)
	if err != nil {
		return err
	}
	for client := range a.arrival {
		if a.skips(client) {
			continue
		}
		if err := a.check(client); err != nil {
			return err
		}
		if generation, known := before[client]; known && !a.skips(client) && after[client] != generation {
			a.refuse(client, ReasonProbeDisabled)
		}
	}
	return nil
}

// refuse takes away the right to query. Only Antigravity has local work that
// does not depend on that right.
func (a *queryAdmission) refuse(client Client, reason Reason) {
	if client == ClientAntigravity {
		a.refused[client] = reason
	} else {
		a.excluded[client] = reason
	}
}

// AcquireDesktopRefresh checks the external query markers independently of
// the lock that protects writes. Exclusions belong to this invocation, even
// after the original query exits.
//
// gates holds what each client was refused when the action arrived. Such a
// client has no marker to check, and the action gains no right to query it
// later. A gate that could not be read decides nothing yet.
func (r *RefreshCore) AcquireDesktopRefresh(ctx context.Context, cutoff time.Time, trigger Trigger, settings Settings, gates map[Client]Reason) (context.Context, *store.Lock, map[Client]Reason, error) {
	admission := queryAdmission{
		root: r, busy: queryInFlightReason(trigger),
		arrival: map[Client]uint64{}, excluded: map[Client]Reason{}, refused: map[Client]Reason{},
	}
	for client, reason := range gates {
		if reason != "" && reason != ReasonProbeFailed && (client != ClientAntigravity || mayQuery(trigger, client)) {
			admission.refuse(client, reason)
		}
	}
	guard := QuotaDeliveryGuard{root: r.root, id: r.id}
	var before map[Client]Generation
	if settings.ProbeEnabled && trigger != TriggerLocalOnly {
		var err error
		before, err = r.queryGenerations(ctx)
		if err != nil {
			return ctx, nil, nil, err
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return ctx, nil, nil, err
		}
		if _, err := guard.checkDirectory(int(r.dir.Fd())); err != nil {
			return ctx, nil, nil, err
		}
		var remaining bool
		for _, client := range quotaQueryClients {
			if !settings.ClientEnabled(client) || admission.skips(client) || trigger == TriggerLocalOnly && client == ClientCodex {
				continue
			}
			if settings.ProbeEnabled && mayQuery(trigger, client) && admission.refused[client] == "" {
				if err := admission.check(client); err != nil {
					return ctx, nil, nil, err
				}
			}
			remaining = remaining || !admission.skips(client)
		}
		if !remaining && admission.conflict {
			return ctx, nil, admission.excluded, nil
		}
		now := time.Now()
		if !now.Before(cutoff) {
			return ctx, nil, nil, store.ErrStateBusy
		}
		// Give the original lock one polling interval, then recheck the
		// markers before competing again against the same absolute cutoff.
		lock, err := store.AcquireQuotaRefreshLockBefore(ctx, r.root, now.Add(min(cutoff.Sub(now), quotaQueryPoll)))
		if errors.Is(err, store.ErrStateBusy) {
			continue
		}
		if err != nil {
			return ctx, nil, nil, err
		}
		if err := admission.recheck(ctx, before); err != nil {
			return ctx, nil, nil, errors.Join(err, lock.Release())
		}
		return context.WithValue(ctx, queryAdmissionKey{}, &admission), lock, admission.excluded, nil
	}
}

func (r *RefreshCore) queryGenerations(ctx context.Context) (map[Client]Generation, error) {
	rows, err := r.core.DB.QueryContext(ctx, `SELECT client, context_generation FROM quota_envelopes_v2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	generations := make(map[Client]Generation)
	for rows.Next() {
		var client Client
		var generation Generation
		if err := rows.Scan(&client, &generation); err != nil {
			return nil, err
		}
		generations[client] = generation
	}
	return generations, rows.Err()
}

// queryInFlightReason is what a refresh reports for a client that is being
// queried: a periodic one just skips it.
func queryInFlightReason(trigger Trigger) Reason {
	if trigger == TriggerBackground {
		return ReasonProbeDisabled
	}
	return RefreshQueryBusy
}

func mayQuery(trigger Trigger, client Client) bool {
	return trigger != TriggerLocalOnly && (client != ClientAntigravity || trigger != TriggerLegacyManual)
}

// admittedQueries returns what AcquireDesktopRefresh decided for ctx.
func admittedQueries(ctx context.Context) queryAdmission {
	if admission, ok := ctx.Value(queryAdmissionKey{}).(*queryAdmission); ok {
		return *admission
	}
	return queryAdmission{}
}

// queryStatus reports how many queries have started for client and whether one
// is running. Nothing is read while the shared lock is held.
func (r *RefreshCore) queryStatus(client Client) (started uint64, inFlight bool, err error) {
	marker, err := openQuotaQueryMarker(r.dir, client)
	if err != nil {
		return 0, false, err
	}
	defer func() { err = errors.Join(err, marker.Close()) }()
	record, err := readQueryRecord(marker)
	if err != nil {
		return 0, false, err
	}
	err = flockQuotaQuery(int(marker.Fd()), unix.LOCK_SH)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return record.Started, true, nil
	}
	if err == nil {
		err = flockQuotaQuery(int(marker.Fd()), unix.LOCK_UN)
	}
	if err != nil {
		return record.Started, false, err
	}
	latest, err := readQueryRecord(marker)
	if err != nil {
		return record.Started, false, err
	}
	running, overdue, err := latest.leftover()
	return record.Started, running && !overdue, err
}

// queryRecord is the content of a marker: how many queries have started, and
// the process group of the running one, named by its leader. The lock alone
// says whether AgentDeck is querying. The group matters when a helper was
// killed: that frees its lock, but the client it had started goes on. It also
// matters when a client could not be ended. A request to the group's leader
// can follow the record.
type queryRecord struct {
	Started        uint64
	PID            int64
	StartedSeconds int64
	StartedMicros  int64
}

// A marker without a complete record has not recorded a query yet.
func readQueryRecord(marker *os.File) (record queryRecord, err error) {
	raw := make([]byte, binary.Size(record))
	n, err := unix.Pread(int(marker.Fd()), raw, 0)
	if err != nil || n != len(raw) {
		return queryRecord{}, err
	}
	_, err = binary.Decode(raw, binary.BigEndian, &record)
	return record, err
}

func writeQueryRecord(marker *os.File, record queryRecord) error {
	raw, err := binary.Append(nil, binary.BigEndian, record)
	if err == nil {
		_, err = marker.WriteAt(raw, 0)
	}
	return err
}

func openQuotaQueryMarker(dir *os.File, client Client) (*os.File, error) {
	name := "quota-query-" + string(client) + ".lock"
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	marker := os.NewFile(uintptr(fd), name)
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 ||
		st.Uid != uint32(os.Geteuid()) || st.Nlink != 1) {
		err = errors.New("expected a private regular file")
	}
	if err != nil {
		_ = marker.Close()
		return nil, fmt.Errorf("validate %s: %w", name, err)
	}
	return marker, nil
}

func flockQuotaQuery(fd, mode int) error {
	for {
		err := unix.Flock(fd, mode|unix.LOCK_NB)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

// quotaQuery holds a client's marker while AgentDeck queries that client.
// failure is set when a client was not started because the marker could not
// name its process, or still named a running one.
type quotaQuery struct {
	marker  *os.File
	path    string
	release func()
	failure error
}

type quotaQueryKey struct{}

// running returns the context for the processes this query starts.
func (q *quotaQuery) running(ctx context.Context) context.Context {
	return context.WithValue(ctx, quotaQueryKey{}, q)
}

// The caller already holds quota-refresh.lock and has passed the client gate.
func beginQuotaQuery(ctx context.Context, dir *os.File, client Client) (*quotaQuery, error) {
	query, err := lockQuotaQuery(ctx, dir, client)
	if err != nil {
		return nil, err
	}
	record, err := readQueryRecord(query.marker)
	if err == nil {
		err = writeQueryRecord(query.marker, queryRecord{Started: record.Started + 1})
	}
	if err != nil {
		query.release()
		return nil, errors.Join(errQuotaQueryMarker, err)
	}
	return query, nil
}

// lockQuotaQuery takes a client's marker and ends an overdue leftover, without
// counting a query. An independent open file description gives flock the same
// behavior for contenders in this process and in another helper.
func lockQuotaQuery(ctx context.Context, dir *os.File, client Client) (*quotaQuery, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	marker, err := openQuotaQueryMarker(dir, client)
	if err != nil {
		return nil, errors.Join(errQuotaQueryMarker, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(marker.Fd()), &st); err != nil {
		_ = marker.Close()
		return nil, errors.Join(errQuotaQueryMarker, err)
	}
	key := quotaQueryFile{uint64(st.Dev), st.Ino}
	if _, active := localQuotaQueries.LoadOrStore(key, struct{}{}); active {
		_ = marker.Close()
		return nil, errQuotaQueryInFlight
	}
	query := &quotaQuery{marker: marker, path: filepath.Join(dir.Name(), marker.Name()), release: sync.OnceFunc(func() {
		_ = marker.Close()
		localQuotaQueries.Delete(key)
	})}
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		err = flockQuotaQuery(int(marker.Fd()), unix.LOCK_EX)
		if err == nil {
			var record queryRecord
			if record, err = readQueryRecord(marker); err != nil {
				break
			}
			if err = query.endLeftover(ctx, record); errors.Is(err, errQuotaQueryInFlight) {
				query.release()
				return nil, err
			} else if err != nil {
				break
			}
			return query, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(quotaQueryPoll):
		}
	}
	query.release()
	return nil, errors.Join(errQuotaQueryMarker, err)
}

func beginCycleQuotaQuery(ctx context.Context, cycle RefreshCycle, path, rootID string, client Client) (*quotaQuery, error) {
	dir, err := openCycleRoot(cycle, path, rootID)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return beginQuotaQuery(ctx, dir, client)
}

// endCycleLeftover ends an overdue leftover ahead of a query that is due but
// not recorded as attempted yet. The marker is taken only if something runs.
func endCycleLeftover(ctx context.Context, cycle RefreshCycle, path, rootID string, client Client) error {
	dir, err := openCycleRoot(cycle, path, rootID)
	if err != nil {
		return err
	}
	defer dir.Close()
	marker, err := openQuotaQueryMarker(dir, client)
	if err != nil {
		return errors.Join(errQuotaQueryMarker, err)
	}
	defer marker.Close()
	if err := (&quotaQuery{marker: marker}).vacant(); !errors.Is(err, errQuotaQueryInFlight) {
		return err
	}
	query, err := lockQuotaQuery(ctx, dir, client)
	if err == nil {
		query.release()
	}
	return err
}

// openCycleRoot opens the state root whose refresh lock cycle holds.
func openCycleRoot(cycle RefreshCycle, path, rootID string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.Join(errQuotaQueryMarker, err)
	}
	dir := os.NewFile(uintptr(fd), path)
	guard := QuotaDeliveryGuard{root: path, id: rootID}
	if _, err := guard.checkDirectory(fd); err != nil || !cycle.lock.AcquiredIn(dir) {
		_ = dir.Close()
		return nil, errors.Join(errQuotaQueryMarker, store.ErrLockLost)
	}
	return dir, nil
}
