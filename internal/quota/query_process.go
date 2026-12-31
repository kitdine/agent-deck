package quota

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Tests replace these to reach the end of a budget and to see which group is
// signaled.
var (
	quotaQueryNow    = time.Now
	killQueryProcess = syscall.Kill
)

// queryGroup is the process group of one client command. A client program can
// be a launcher that ends before the process doing the work, so the group is
// led by an idle process of our own.
//
// The ID of a process that has ended can be given to another one, and a list
// of processes is out of date as soon as it has been read. So a signal is only
// sent to an ID that nothing else can have at that moment:
//   - The helper that started a group signals it until it has collected the
//     leader (kill, end). A child that has not been collected keeps its ID even
//     when it has ended, and the leader's ID is the group's.
//   - That helper signals the client until it has seen the client end (cancel,
//     wait). It collects the client only after that.
//   - The leader signals its own group (queryLeader). The ID is that of the
//     sender, which is alive.
//
// Nothing else may signal a query. After its helper was killed only the last
// way is left, so another helper asks the leader and sends no signal itself.
// The kernel looks up the members of a group when it sends the signal, so a
// process that has left the group is not reached.
type queryGroup struct {
	leader, client *exec.Cmd
	query          *quotaQuery
	unwatch        func() bool
	mu             sync.Mutex
	exited, ended  bool
}

type queryGroupMember struct {
	pid, parent int
	started     time.Time
	zombie      bool
}

// startQueryProcess starts cmd in a process group that is named in the marker
// of the query ctx belongs to. The marker comes first: once a helper has been
// killed, it is all that shows what the helper left running. The end of ctx
// ends the whole group; killed runs if that is what ended cmd. The caller uses
// wait instead of cmd.Wait, and end after that. cmd has no context of its own,
// because os/exec would signal it without regard to the rules above.
func startQueryProcess(ctx context.Context, cmd *exec.Cmd, killed func()) (*queryGroup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	group := &queryGroup{leader: exec.Command(queryLeader[0], queryLeader[1:]...), client: cmd}
	group.query, _ = ctx.Value(quotaQueryKey{}).(*quotaQuery)
	group.leader.Env, group.leader.Dir = []string{}, "/"
	if group.query != nil {
		if err := group.query.vacant(); err != nil {
			group.query.failure = err
			return nil, err
		}
		group.leader.Env = []string{"MARKER=" + group.query.path}
	}
	group.leader.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The leader waits for the end of this pipe, which this process holds.
	input, err := group.leader.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := group.leader.Start(); err != nil {
		return nil, err
	}
	if group.query != nil {
		record, err := group.query.register(group.leader.Process.Pid)
		if err == nil {
			_, err = fmt.Fprintln(input, record.endRequest())
		}
		if err != nil {
			group.end()
			group.query.failure = errors.Join(errQuotaQueryMarker, err)
			return nil, group.query.failure
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: group.leader.Process.Pid}
	if err := cmd.Start(); err != nil {
		group.end()
		return nil, err
	}
	group.unwatch = context.AfterFunc(ctx, func() { group.cancel(killed) })
	return group, nil
}

// cancel ends the client and everything else in its group.
func (g *queryGroup) cancel(killed func()) {
	g.mu.Lock()
	// The client may have moved to another group. One that has ended by itself
	// was not canceled.
	if !g.exited && g.client.Process.Kill() == nil && killed != nil {
		killed()
	}
	g.mu.Unlock()
	g.kill()
}

// wait returns once the client has ended.
func (g *queryGroup) wait() error {
	if awaitClientExit(g.client.Process.Pid) {
		g.mu.Lock()
		g.exited = true
		g.mu.Unlock()
	}
	return g.client.Wait()
}

func (g *queryGroup) kill() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.ended {
		_ = killQueryProcess(-g.leader.Process.Pid, syscall.SIGKILL)
	}
}

// end leaves nothing of the group running. The killed leader is collected
// last. If a process does not end in time, the marker goes on naming the
// group. That is what tells the next command of this query, and any other
// query, not to start beside it.
func (g *queryGroup) end() {
	if g.unwatch != nil {
		g.unwatch()
	}
	var gone bool
	for until := time.Now().Add(refreshProcessExit); !gone && time.Now().Before(until); {
		g.kill()
		running, _, err := queryGroupRuns(g.leader.Process.Pid, nil)
		if gone = err == nil && !running; !gone {
			time.Sleep(quotaQueryPoll / 5)
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ended = true
	_ = g.leader.Wait()
	if g.query != nil && gone {
		g.query.clear()
	}
}

// vacant reports the previous command of this query as a query in flight if
// its group did not end.
func (q *quotaQuery) vacant() error {
	record, err := readQueryRecord(q.marker)
	if err == nil {
		var running bool
		if running, _, err = record.leftover(); running {
			return errQuotaQueryInFlight
		}
	}
	if err != nil {
		return errors.Join(errQuotaQueryMarker, err)
	}
	return nil
}

// register names a process group in the marker by its leader.
func (q *quotaQuery) register(group int) (queryRecord, error) {
	members, err := queryGroupMembers(group)
	if errors.Is(err, errors.ErrUnsupported) {
		return queryRecord{}, nil
	}
	if err != nil {
		return queryRecord{}, err
	}
	record, err := readQueryRecord(q.marker)
	if err != nil {
		return record, err
	}
	for _, member := range members {
		if member.pid == group {
			record.PID = int64(group)
			record.StartedSeconds, record.StartedMicros = member.started.Unix(), int64(member.started.Nanosecond()/1000)
			return record, writeQueryRecord(q.marker, record)
		}
	}
	return record, errors.New("a query group has lost its leader")
}

func (q *quotaQuery) clear() {
	if record, err := readQueryRecord(q.marker); err == nil {
		_ = writeQueryRecord(q.marker, queryRecord{Started: record.Started})
	}
}

// queryGroupRuns says whether anything still runs in a group apart from its
// leader and the leader's own children. If started is given, the group counts
// only as the one whose leader started then: identified says that this leader
// still runs. A different process with the leader's ID proves that the group
// ended. The answer is about the past. It must not become a signal.
func queryGroupRuns(group int, started *time.Time) (running, identified bool, err error) {
	members, err := queryGroupMembers(group)
	if errors.Is(err, errors.ErrUnsupported) {
		return false, false, nil
	}
	for _, member := range members {
		switch {
		case member.pid == group && started != nil && !member.started.Equal(*started):
			return false, false, nil
		case member.pid == group:
			identified = !member.zombie
		case !member.zombie && member.parent != group:
			running = true
		}
	}
	return running, identified, err
}

// leftover says whether something of the recorded query still runs, although
// no helper waits for it. overdue says that it is known to be that query and
// has outlived the budget of the refresh it belonged to.
func (r queryRecord) leftover() (running, overdue bool, err error) {
	if r.PID <= 0 {
		return false, false, nil
	}
	started := time.Unix(r.StartedSeconds, r.StartedMicros*1000)
	running, identified, err := queryGroupRuns(int(r.PID), &started)
	return running, identified && quotaQueryNow().Sub(started) >= RefreshTimeout, err
}

// endRequest is the line that asks a group's leader to end the group. Every
// leader is told the one it obeys, and no two groups share an ID and a start.
func (r queryRecord) endRequest() string {
	return fmt.Sprintf("end %d %d %d", r.PID, r.StartedSeconds, r.StartedMicros)
}

// endLeftover makes room for a new query. A leftover within its budget is a
// query in flight. An overdue one is ended before the new one starts, and is
// in flight as well if it does not end before ctx does. Its leader does that,
// asked through the marker. If the leader ends after it was identified here,
// the request reaches nobody.
func (q *quotaQuery) endLeftover(ctx context.Context, record queryRecord) error {
	for asked := false; ; {
		running, overdue, err := record.leftover()
		if err != nil || !running {
			return err
		}
		if !asked && !overdue || ctx.Err() != nil {
			return errQuotaQueryInFlight
		}
		if !asked {
			// The request follows the record as a line of its own.
			if _, err := q.marker.WriteAt([]byte("\n"+record.endRequest()+"\n"), int64(binary.Size(record))); err != nil {
				return err
			}
			asked = true
		}
		select {
		case <-ctx.Done():
		case <-time.After(quotaQueryPoll):
		}
	}
}
