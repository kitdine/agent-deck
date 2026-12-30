package quota

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kitdine/agent-deck/internal/buildinfo"
)

// With codex-cli 0.172.0, account/read was measured at 1.2–1.9 s, too close
// to the former 2 s limit, so it gets the same allowance as rateLimits.
// The Codex branch stays far below the Claude probe budget.
const codexIdentityTimeout = 5 * time.Second

// ProbeCodexCycle returns only due sides. The scheduler supplies trigger and
// retry timestamps on Failure before CommitCodexCycle, as for other probes.
func ProbeCodexCycle(ctx context.Context, observedAt time.Time, identityDue, usageDue bool) CodexCycleResult {
	result, _ := probeCodexCycle(ctx, observedAt, identityDue, usageDue, DefaultCodexTimeout, codexIdentityTimeout, codexWorkspaceAccountKey)
	return result
}

// codexDeclaredString validates a schema field declared as a string. It is
// only invoked when the key is present, and then rejects null as well as any
// other non-string value; the value itself is discarded.
type codexDeclaredString struct{}

func (*codexDeclaredString) UnmarshalJSON(raw []byte) error {
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if s == nil {
		return errors.New("declared string is null")
	}
	return nil
}

// codexWorkspaceAccountKey reads workspaceRouting.chatgptAccountId, the
// account/read field that codex-cli 0.172.0's schema declares and that
// carries the same value as rateLimits accountId
// (testdata/codex-identity-schema-0.172.0.json). An absent, empty or
// non-string value yields no key, so the association stays unconfirmed.
func codexWorkspaceAccountKey(raw json.RawMessage) []byte {
	var v struct {
		WorkspaceRouting *struct {
			ChatgptAccountID json.RawMessage `json:"chatgptAccountId"`
		} `json:"workspaceRouting"`
	}
	if json.Unmarshal(raw, &v) != nil || v.WorkspaceRouting == nil {
		return nil
	}
	var key string
	if json.Unmarshal(v.WorkspaceRouting.ChatgptAccountID, &key) != nil || key == "" {
		return nil
	}
	return []byte(key)
}

type codexReply struct {
	raw     json.RawMessage
	failure *CodexFailureError
	at      time.Time
}

// Only registered requests receive replies. The scanner never blocks on a
// consumer that timed out, and never decodes unattended result payloads.
type codexDispatch struct {
	mu       sync.Mutex
	wait     map[int]chan codexReply
	terminal *CodexFailureError
}

func (d *codexDispatch) fail(kind CodexFailureKind) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.terminal = &CodexFailureError{Kind: kind}
	for id, ch := range d.wait {
		ch <- codexReply{failure: d.terminal}
		delete(d.wait, id)
	}
}

func (d *codexDispatch) read(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e struct {
			ID, Method, Result, Error json.RawMessage
		}
		if line[0] != '{' || json.Unmarshal(line, &e) != nil {
			d.fail(CodexFailureMalformed)
			return
		}
		if len(e.Method) != 0 || len(e.ID) == 0 {
			continue
		}
		var id *int
		if json.Unmarshal(e.ID, &id) != nil {
			d.fail(CodexFailureMalformed)
			return
		}
		if id == nil {
			continue
		}
		d.mu.Lock()
		if ch := d.wait[*id]; ch != nil {
			reply := codexReply{raw: e.Result, at: time.Now()}
			if len(e.Error) > 0 && !bytes.Equal(e.Error, []byte("null")) {
				reply.raw = nil
				reply.failure = &CodexFailureError{Kind: CodexFailureServerError}
				var serverError struct{ Message string }
				if *id == 2 && json.Unmarshal(e.Error, &serverError) == nil &&
					strings.EqualFold(strings.TrimSpace(serverError.Message), "not logged in") {
					reply.failure.Err = errProbeAuthentication
				}
			}
			delete(d.wait, *id)
			ch <- reply
		}
		d.mu.Unlock()
	}
	d.fail(CodexFailureExit)
}

func (d *codexDispatch) request(ctx context.Context, stdin io.Writer, id int, method string, params any, budget time.Duration) codexReply {
	ch := make(chan codexReply, 1)
	d.mu.Lock()
	if d.terminal != nil {
		failure := d.terminal
		d.mu.Unlock()
		return codexReply{failure: failure}
	}
	d.wait[id] = ch
	d.mu.Unlock()
	defer func() { d.mu.Lock(); delete(d.wait, id); d.mu.Unlock() }()
	if json.NewEncoder(stdin).Encode(struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}{id, method, params}) != nil {
		return codexReply{failure: &CodexFailureError{Kind: CodexFailureExit}}
	}
	if budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	select {
	case reply := <-ch:
		deadline, limited := ctx.Deadline()
		if ctx.Err() == nil && (!limited || reply.at.IsZero() || reply.at.Before(deadline)) {
			return reply
		}
	case <-ctx.Done():
	}
	return codexReply{failure: &CodexFailureError{Kind: CodexFailureDeadline}}
}

// keyReader extracts the certified common key from account/read; userId is
// not the rate-limits accountId. Only a schema with a certified equivalent
// may supply an extractor. Its bytes never leave this adapter.
type codexKeyReader func(json.RawMessage) []byte

func probeCodexCycle(parent context.Context, at time.Time, identity, usage bool, base, sub time.Duration, keyReader codexKeyReader) (CodexCycleResult, *CodexFailureError) {
	if !identity && !usage {
		return CodexCycleResult{}, nil
	}
	errReply := func(k CodexFailureKind) codexReply { return codexReply{failure: &CodexFailureError{Kind: k}} }
	var ir, ur codexReply
	total := base
	if identity && usage {
		total += sub
	}
	ctx, cancel := context.WithTimeout(parent, total)
	defer cancel()
	// startQueryProcess ends the command, not os/exec.
	cmd := newCodexCommand(context.WithoutCancel(ctx))
	cmd.WaitDelay = 500 * time.Millisecond
	var killedAtDeadline atomic.Bool
	killed := func() {
		if ctx.Err() == context.DeadlineExceeded {
			killedAtDeadline.Store(true)
		}
	}
	// Own the read descriptor so Wait and the scanner can run independently;
	// closing it after Wait also wakes a reader if a descendant inherited stdout.
	transport := func() CodexFailureKind {
		in, err := cmd.StdinPipe()
		if err != nil {
			return CodexFailureSpawn
		}
		defer in.Close()
		r, w, err := os.Pipe()
		if err != nil {
			return CodexFailureSpawn
		}
		defer r.Close()
		cmd.Stdout = w
		group, err := startQueryProcess(ctx, cmd, killed)
		w.Close()
		if err != nil {
			return CodexFailureSpawn
		}
		d := codexDispatch{wait: map[int]chan codexReply{}}
		done := make(chan struct{})
		go func() { defer close(done); d.read(r) }()
		init := d.request(ctx, in, 1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "agentdeck", "version": buildinfo.Version}}, 0)
		if init.failure != nil {
			ir, ur = init, init
		} else if len(init.raw) == 0 || init.raw[0] != '{' {
			ir, ur = errReply(CodexFailureMalformed), errReply(CodexFailureMalformed)
		} else if _, err = io.WriteString(in, "{\"method\":\"initialized\"}\n"); err != nil {
			ir, ur = errReply(CodexFailureExit), errReply(CodexFailureExit)
		} else {
			if identity {
				ir = d.request(ctx, in, 3, "account/read", map[string]bool{"refreshToken": false}, sub)
			}
			if usage {
				ur = d.request(ctx, in, 2, "account/rateLimits/read", nil, 0)
			}
		}
		in.Close()
		err = group.wait()
		group.end()
		r.Close()
		<-done
		if err != nil {
			// An expired context alone does not establish why the process
			// exited. A deadline kill must also match its observed status.
			if killedAtDeadline.Load() && cmd.ProcessState != nil {
				if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGKILL {
					return CodexFailureDeadline
				}
			}
			return CodexFailureExit
		}
		return 0
	}()
	if transport == CodexFailureDeadline && usage && ur.at.IsZero() {
		// A deadline while waiting for usage leaves the earlier identity
		// outcome intact. EOF can race the deadline after the child is killed.
		if ur.failure == nil || ur.failure.Kind == CodexFailureExit {
			ur = errReply(transport)
		}
	} else if transport != 0 {
		ir, ur = errReply(transport), errReply(transport)
	}
	if parent.Err() != nil {
		ir, ur = errReply(CodexFailureDeadline), errReply(CodexFailureDeadline)
	}
	var result CodexCycleResult
	var account struct {
		Account            *struct{ Type, Email, WorkspaceName, PlanType string }
		RequiresOpenaiAuth *bool
		UserID             string // deny-list only; never an association key
		// Typed only so that a mistyped schema field fails the decode as
		// parse_failed (A2); its value is read by keyReader alone. An absent
		// or null routing object, or an absent key, leaves the association
		// unconfirmed.
		WorkspaceRouting *struct {
			ChatgptAccountID codexDeclaredString `json:"chatgptAccountId"`
		} `json:"workspaceRouting"`
	}
	var key []byte
	decodeErr := json.Unmarshal(ir.raw, &account)
	if ir.failure == nil && keyReader != nil {
		key = keyReader(ir.raw)
	}
	var limits struct{ AccountID string }
	_ = json.Unmarshal(ur.raw, &limits)
	var email, local string
	if account.Account != nil {
		email = account.Account.Email
		local, _, _ = strings.Cut(email, "@")
	}
	forbidden := newIdentityForbiddenSet(local, email, account.UserID, limits.AccountID, string(key))
	if identity {
		obs := IdentityObservation{Failure: IdentityIncomparable}
		switch {
		case ir.failure != nil:
			obs.Failure = IdentityProbeFailed
			if ir.failure.Kind == CodexFailureMalformed {
				obs.Failure = IdentityParseFailed
			}
		case decodeErr != nil || account.RequiresOpenaiAuth == nil:
			obs.Failure = IdentityParseFailed
		case account.Account == nil:
			if *account.RequiresOpenaiAuth {
				obs = IdentityObservation{State: IdentitySignedOut}
			}
		case account.Account.Type == "apiKey":
			obs = IdentityObservation{State: IdentityNonSubscription}
		case account.Account.Type == "chatgpt":
			if _, _, masked, ok := maskedIdentityEmail(email); ok {
				a := account.Account
				org := OrgUnknown
				if a.WorkspaceName != "" {
					org = OrgWorkspace
				}
				obs = IdentityObservation{State: IdentityIdentified, accountKind: "chatgpt", Display: IdentityDisplay{EmailMasked: masked, OrganizationKind: org, OrganizationName: sanitizeIdentityName(a.WorkspaceName, forbidden), Plan: PlanSources{planType: sanitizeIdentityPlan(a.PlanType, forbidden)}}}
			}
		}
		result.Identity = &obs
		if obs.State == IdentityIdentified {
			result.proof.identityDigest = accountDigest(ClientCodex, string(key))
		}
	}
	if usage {
		if ur.failure == nil {
			value, unsafe, err := parseScreenedLimits(ur.raw, at, forbidden)
			if err != nil {
				ur = errReply(CodexFailureMalformed)
			} else {
				value.planUnsafe = unsafe
				result.Usage = &value
				result.proof.matched = result.Identity != nil && result.Identity.State == IdentityIdentified && len(key) > 0 && bytes.Equal(key, []byte(value.AccountID))
			}
		}
		if ur.failure != nil {
			result.Failure = &UsageFailure{
				Reason: ur.failure.Kind.Reason(), FailureObservedAt: at,
				authenticationFailed: probeAuthenticationFailed(ur.failure),
			}
		}
	}
	return result, ur.failure
}
