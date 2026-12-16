//go:build pricingacceptance

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	freshnessNow           = "2027-01-07T12:00:00Z"
	freshnessDownloadAt    = "2026-12-20T09:10:02Z"
	freshnessFailureAt     = "2027-01-07T11:30:05Z"
	freshnessCatalogAPath  = acceptanceDirectory + "/models-dev-a.json"
	freshnessCatalogBPath  = acceptanceDirectory + "/models-dev-b.json"
	freshnessLastAttempt   = "price_update_last_attempt"
	freshnessCurrentDamage = "current-catalog-time"
	freshnessHistoryDamage = "history-catalog-time"
	freshnessModelDamage   = "history-model-time"
	// This model's standard bundled rates match A, including in bundled-only scenarios.
	freshnessModel       = "gpt-5.4"
	freshnessInputPrice  = 2.5
	freshnessOutputPrice = 15.0
	freshnessInput       = 4000
	freshnessOutput      = 2000
)

type freshnessStep struct {
	at        string
	operation string
}

const (
	downloadA    = "download A"
	importA      = "import A"
	importB      = "import B"
	networkFail  = "error:network"
	httpNotFound = "status:404"
)

type freshnessScenario struct {
	steps           []freshnessStep
	now             string
	damage          string
	previousDay     bool
	legacy          bool
	omitFailureTime bool
}

var freshnessScenarios = map[string]freshnessScenario{
	"bundled":                  {},
	"download":                 {steps: []freshnessStep{{freshnessDownloadAt, downloadA}}},
	"redownload":               {steps: []freshnessStep{{"2026-11-01T08:00:00Z", downloadA}, {"2027-01-07T11:00:00Z", downloadA}}},
	"file-import":              {steps: []freshnessStep{{"2027-01-04T18:00:41Z", importA}}},
	"file-import-confirmed":    {steps: []freshnessStep{{freshnessDownloadAt, downloadA}, {"2027-01-06T10:00:00Z", importA}}},
	"file-reimport":            {steps: []freshnessStep{{"2026-11-20T07:00:00Z", importA}, {"2027-01-07T08:00:00Z", importA}}},
	"update-failed":            {steps: []freshnessStep{{freshnessFailureAt, networkFail}}},
	"current-update-failed":    {steps: []freshnessStep{{freshnessDownloadAt, downloadA}, {freshnessFailureAt, networkFail}}},
	"unverified-update-failed": {steps: []freshnessStep{{"2027-01-04T18:00:41Z", importA}, {freshnessFailureAt, networkFail}}},
	"one-day":                  {steps: []freshnessStep{{"2027-01-06T10:00:00Z", downloadA}}},
	"one-day-update-failed":    {steps: []freshnessStep{{"2027-01-06T10:00:00Z", downloadA}, {freshnessFailureAt, networkFail}}},
	"failure-time-missing": {
		steps:           []freshnessStep{{freshnessDownloadAt, downloadA}, {"2027-01-07T02:00:00Z", downloadA}, {freshnessFailureAt, httpNotFound}},
		omitFailureTime: true,
	},
	"legacy": {steps: []freshnessStep{{"2026-12-30T16:00:00Z", importA}}, legacy: true},
	"time-missing": {
		steps: []freshnessStep{{"2026-12-30T16:00:00Z", importA}}, damage: freshnessCurrentDamage,
	},
	"time-missing-failed": {
		steps: []freshnessStep{{"2026-12-30T16:00:00Z", importA}, {"2026-12-31T23:30:00Z", networkFail}}, damage: freshnessCurrentDamage,
	},
	"future-confirmation":      {steps: []freshnessStep{{"2027-02-01T00:00:00Z", downloadA}}},
	"future-first-seen-failed": {steps: []freshnessStep{{"2027-02-01T00:00:00Z", importA}, {freshnessFailureAt, networkFail}}},
	"alternating-file":         {steps: []freshnessStep{{freshnessDownloadAt, downloadA}, {"2027-01-05T12:00:00Z", importB}}},
	"alternating": {
		steps: []freshnessStep{{freshnessDownloadAt, downloadA}, {"2027-01-05T12:00:00Z", importB}, {"2027-01-07T09:00:00Z", downloadA}},
	},
	"29-day":              {steps: []freshnessStep{{"2026-12-09T12:00:00Z", downloadA}}, previousDay: true},
	"cross-day-threshold": {steps: []freshnessStep{{"2026-12-10T08:00:00Z", downloadA}, {"2027-01-06T09:00:00Z", networkFail}}},
	"same-day-threshold": {
		steps: []freshnessStep{{"2026-12-09T12:00:00Z", downloadA}, {"2027-01-06T09:00:00Z", networkFail}}, now: "2027-01-08T11:58:00Z",
	},
	"history-catalog-time": {steps: []freshnessStep{{"2026-12-19T12:00:00Z", importB}, {freshnessDownloadAt, downloadA}}, damage: freshnessHistoryDamage},
	"history-model-time":   {steps: []freshnessStep{{"2026-12-19T12:00:00Z", importB}, {freshnessDownloadAt, downloadA}}, damage: freshnessModelDamage},
}

func addPricingAcceptanceCommands(root *cobra.Command, opts *commandOptions) {
	prepare := root.PersistentPreRunE
	root.PersistentPreRunE = func(command *cobra.Command, args []string) error {
		home := os.Getenv("HOME")
		state := filepath.Join(home, ".agentdeck-dev")
		if opts.stateDir != "" && opts.stateDir != state {
			return &inputError{err: errors.New("acceptance build requires state inside its isolated HOME")}
		}
		info, err := os.Lstat(state)
		if !errors.Is(err, fs.ErrNotExist) && (err != nil || !info.IsDir()) {
			return errors.New("acceptance build requires a physical state directory inside its HOME")
		}
		return prepare(command, args)
	}
	command := &cobra.Command{
		Use:   "acceptance",
		Short: "Prepare isolated pricing acceptance fixtures",
		Args:  exactArgs(0),
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			if err := opts.validateFormat(); err != nil {
				return err
			}
			if opts.stateDir != "" || opts.format == "ndjson" {
				return &inputError{err: errors.New("acceptance requires the default isolated state and text or json format")}
			}
			return nil
		},
	}
	command.AddCommand(
		newAcceptanceSeedFreshnessCommand(opts),
		newAcceptancePriceUpdateCommand(opts),
		newAcceptanceSetClockCommand(opts),
		newAcceptanceSeedPricingCommand(opts),
	)
	root.AddCommand(command)
}

func newAcceptanceSeedFreshnessCommand(opts *commandOptions) *cobra.Command {
	var scenarioName, damage string
	command := &cobra.Command{
		Use:   "seed-freshness",
		Short: "Seed a synthetic F-PRICING-2 scenario",
		Long:  "Seed a synthetic F-PRICING-2 scenario. Available scenarios: " + strings.Join(slices.Sorted(maps.Keys(freshnessScenarios)), ", "),
		Args:  exactArgs(0),
		RunE: func(command *cobra.Command, _ []string) error {
			scenario, ok := freshnessScenarios[scenarioName]
			if !ok {
				return &inputError{err: fmt.Errorf("unknown freshness scenario %q", scenarioName)}
			}
			if command.Flags().Changed("damage") && (damage == "" || damage != scenario.damage) {
				return &inputError{err: fmt.Errorf("damage %q is not valid for scenario %q", damage, scenarioName)}
			}
			root, err := openAcceptanceHome()
			if err != nil {
				return err
			}
			defer root.Close()
			result, err := seedFreshness(command.Context(), opts, root, scenario, damage)
			if err != nil {
				return err
			}
			result["scenario"] = scenarioName
			summary := fmt.Sprintf("SCENARIO %s\nCATALOG %s\nEXPECTED AMOUNT (USD) %s\nREQUESTS %d",
				scenarioName, result["catalog_path"], result["expected_amount_usd"], result["requests"])
			return writeAcceptanceResult(opts, command, result, summary)
		},
	}
	command.Flags().StringVar(&scenarioName, "scenario", "", "F-PRICING-2 scenario")
	command.Flags().StringVar(&damage, "damage", "", "Damage one fixture row while the app is stopped: current-catalog-time, history-catalog-time, or history-model-time")
	_ = command.MarkFlagRequired("scenario")
	return command
}

func seedFreshness(ctx context.Context, opts *commandOptions, root *os.Root, scenario freshnessScenario, damage string) (map[string]any, error) {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	catalogA, err := freshnessCatalog(1)
	if err != nil {
		return nil, err
	}
	existing := len(entries) != 0
	if existing {
		if damage == "" {
			return nil, errors.New("seed-freshness requires an empty acceptance HOME")
		}
		seeded, err := readAcceptanceFile(root, freshnessCatalogAPath, 32<<20)
		if err != nil || !bytes.Equal(seeded, catalogA) {
			return nil, errors.New("damage requires a seeded freshness fixture")
		}
	}
	database, err := openFreshnessStore(ctx, opts, root)
	if err != nil {
		return nil, err
	}
	defer database.Close()
	var requests int
	if !existing {
		requests, err = populateFreshness(ctx, root, database, scenario, catalogA)
		if err != nil {
			return nil, err
		}
	}
	if damage != "" {
		if err := damageFreshness(ctx, database, catalogA, damage); err != nil {
			return nil, err
		}
	}
	const amount = (freshnessInput*freshnessInputPrice + freshnessOutput*freshnessOutputPrice) / 1_000_000
	return map[string]any{
		"catalog_path": filepath.Join(root.Name(), freshnessCatalogAPath), "damage": damage,
		"expected_amount_usd": fmt.Sprintf("%.6f", amount), "requests": requests,
	}, nil
}

func populateFreshness(ctx context.Context, root *os.Root, database *store.Store, scenario freshnessScenario, catalogA []byte) (int, error) {
	if err := root.MkdirAll(acceptanceDirectory, 0o700); err != nil {
		return 0, err
	}
	if err := root.WriteFile(freshnessCatalogAPath, catalogA, 0o600); err != nil {
		return 0, err
	}
	service := usage.New(database, root.Name())
	var requests int
	for _, step := range scenario.steps {
		at, err := time.Parse(time.RFC3339, step.at)
		if err != nil {
			return requests, err
		}
		service.Now = func() time.Time { return at }
		var data []byte
		var path, response string
		switch step.operation {
		case downloadA:
			data = catalogA
		case importA:
			path = filepath.Join(root.Name(), freshnessCatalogAPath)
		case importB:
			catalogB, err := freshnessCatalog(2)
			if err != nil {
				return requests, err
			}
			if err = root.WriteFile(freshnessCatalogBPath, catalogB, 0o600); err != nil {
				return requests, err
			}
			path = filepath.Join(root.Name(), freshnessCatalogBPath)
		case networkFail, httpNotFound:
			response = step.operation
		}
		client, count := freshnessHTTPResponse(data, response)
		_, err = service.UpdateModelsDev(ctx, path, client)
		requests += *count
		if (err != nil) != (response != "") {
			return requests, fmt.Errorf("freshness fixture %s at %s: expected failure=%t, got %v", step.operation, step.at, response != "", err)
		}
	}
	// These historical shapes cannot be written by the current update service.
	switch {
	case scenario.legacy:
		if _, err := database.DB.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, freshnessLastAttempt); err != nil {
			return requests, err
		}
	case scenario.omitFailureTime:
		if _, err := database.DB.ExecContext(ctx, `UPDATE settings SET value=json_remove(value,'$.at') WHERE key=? AND json_extract(value,'$.outcome')='failed'`, freshnessLastAttempt); err != nil {
			return requests, err
		}
	}
	now := scenario.now
	if now == "" {
		now = freshnessNow
	}
	instant, err := time.Parse(time.RFC3339, now)
	if err != nil {
		return requests, err
	}
	if err := writeFreshnessSessions(root, instant, scenario.previousDay); err != nil {
		return requests, err
	}
	zone := "UTC"
	return requests, writeAcceptanceClock(root, acceptanceClock{SchemaVersion: 1, Now: instant, TimeZone: &zone})
}

func freshnessCatalog(fillerPrice float64) ([]byte, error) {
	type rates struct {
		Input  float64 `json:"input"`
		Output float64 `json:"output"`
	}
	type model struct {
		Cost rates `json:"cost"`
	}
	type provider struct {
		Models map[string]model `json:"models"`
	}
	openai := map[string]model{freshnessModel: {Cost: rates{freshnessInputPrice, freshnessOutputPrice}}}
	anthropic := map[string]model{}
	filler := model{Cost: rates{fillerPrice, 2}}
	// UpdateModelsDev checks catalog breadth before accepting a response.
	for index := range 89 {
		openai[fmt.Sprintf("gpt-acceptance-%02d", index)] = filler
	}
	for index := range 12 {
		anthropic[fmt.Sprintf("claude-acceptance-%02d", index)] = filler
	}
	return json.Marshal(map[string]provider{"openai": {openai}, "anthropic": {anthropic}})
}

func writeFreshnessSessions(root *os.Root, now time.Time, previousDay bool) error {
	const directory = ".codex/sessions"
	if err := root.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	events := []time.Time{now.Add(-2 * time.Hour)}
	if previousDay {
		events = append(events, now.AddDate(0, 0, -1))
	}
	for index, event := range events {
		at := event.Format(time.RFC3339)
		id := fmt.Sprintf("agentdeck-freshness-%d", index+1)
		body := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q}}
{"timestamp":%q,"type":"turn_context","payload":{"turn_id":"fixture-turn","model":%q}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"output_tokens":%d}}}}
`, at, id, at, freshnessModel, at, freshnessInput, freshnessOutput)
		if err := root.WriteFile(directory+"/"+id+".jsonl", []byte(body), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func openFreshnessStore(ctx context.Context, opts *commandOptions, root *os.Root) (*store.Store, error) {
	state, err := opts.stateRoot()
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(root.Name(), state)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		return nil, errors.New("acceptance state must stay inside the isolated HOME")
	}
	// SQLite opens sidecar paths by name. Reject link aliases in a prepared state.
	if err := fs.WalkDir(root.FS(), relative, func(path string, entry fs.DirEntry, err error) error {
		if path == relative && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || !ok || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) {
			return fmt.Errorf("unsafe file in acceptance state: %s", path)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return store.Open(ctx, state)
}

func damageFreshness(ctx context.Context, database *store.Store, catalogA []byte, damage string) error {
	digestA := fmt.Sprintf("%x", sha256.Sum256(catalogA))
	versionA := "models-dev-" + digestA
	catalogB, err := freshnessCatalog(2)
	if err != nil {
		return err
	}
	versionB := fmt.Sprintf("models-dev-%x", sha256.Sum256(catalogB))
	// Each statement changes one time on the specified fixture. The normal
	// serving revision triggers observe that write in the same transaction.
	const activeA = ` AND (SELECT value FROM settings WHERE key='active_models_dev_catalog')=?`
	var result sql.Result
	switch damage {
	case freshnessCurrentDamage:
		result, err = database.DB.ExecContext(ctx, `UPDATE price_catalogs SET effective_from='not-a-time'
WHERE version=? AND effective_from!='not-a-time' AND NOT EXISTS (SELECT 1 FROM settings WHERE key=?)`+activeA,
			versionA, "price_catalog_confirmed_online:"+digestA, versionA)
	case freshnessHistoryDamage:
		result, err = database.DB.ExecContext(ctx, `UPDATE price_catalogs SET effective_from='not-a-time' WHERE version=? AND effective_from!='not-a-time'`+activeA, versionB, versionA)
	case freshnessModelDamage:
		result, err = database.DB.ExecContext(ctx, `UPDATE model_prices SET effective_from='not-a-time' WHERE catalog_version=? AND model=? AND effective_from!='not-a-time'`+activeA, versionB, freshnessModel, versionA)
	default:
		return fmt.Errorf("unknown freshness damage %q", damage)
	}
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err == nil && changed != 1 {
		return fmt.Errorf("%s requires one intact fixture row, changed %d", damage, changed)
	}
	return err
}

type freshnessTransport func(*http.Request) (*http.Response, error)

func (transport freshnessTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func freshnessHTTPResponse(data []byte, response string) (*http.Client, *int) {
	var requests int
	client := &http.Client{Transport: freshnessTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		if request.Method != http.MethodGet || request.URL.String() != usage.ModelsDevURL {
			return nil, errors.New("unexpected acceptance price request")
		}
		if response == networkFail {
			return nil, errors.New("synthetic network failure")
		}
		status := http.StatusOK
		if response == httpNotFound {
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	return client, &requests
}

func newAcceptancePriceUpdateCommand(opts *commandOptions) *cobra.Command {
	var response string
	command := &cobra.Command{
		Use:   "price-update",
		Short: "Exercise price update with a local response",
		Args:  exactArgs(0),
		RunE: func(command *cobra.Command, _ []string) error {
			root, err := openAcceptanceHome()
			if err != nil {
				return err
			}
			defer root.Close()
			clock, _, err := readAcceptanceClock(root)
			if err != nil {
				return err
			}
			if clock == nil {
				return errors.New("price-update requires an acceptance clock")
			}
			var data []byte
			if response != networkFail && response != httpNotFound {
				path := response
				if filepath.IsAbs(path) {
					path, err = filepath.Rel(root.Name(), path)
				}
				if err != nil || !filepath.IsLocal(path) {
					return &inputError{err: errors.New("response file must be inside the acceptance HOME")}
				}
				data, err = readAcceptanceFile(root, path, 32<<20)
				if err != nil {
					return err
				}
			}
			ctx := command.Context()
			database, err := openFreshnessStore(ctx, opts, root)
			if err != nil {
				return err
			}
			defer database.Close()
			service := usage.New(database, root.Name())
			service.Now = func() time.Time { return clock.Now }
			client, requests := freshnessHTTPResponse(data, response)
			result, updateErr := service.UpdateModelsDev(ctx, "", client)
			if result == nil {
				result = map[string]any{}
			}
			result["requests"] = *requests
			result["updated"] = updateErr == nil
			return errors.Join(updateErr, writeAcceptanceResult(opts, command, result, fmt.Sprintf("REQUESTS %d", *requests)))
		},
	}
	command.Flags().StringVar(&response, "respond", "", "Catalog file inside HOME, status:404, or error:network")
	_ = command.MarkFlagRequired("respond")
	return command
}
