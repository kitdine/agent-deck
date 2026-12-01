// Command genprices builds the embedded price catalog from a fixed models.dev snapshot.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kitdine/agent-deck/internal/usage"
)

func main() {
	snapshot := flag.String("snapshot", "tools/genprices/models-dev-20261130.json.gz", "pinned models.dev JSON or gzip snapshot")
	retrieved := flag.String("retrieved-at", "2026-11-30T14:26:17Z", "snapshot retrieval time (RFC 3339)")
	fallback := flag.String("fallback", "tools/genprices/litellm-rc1-fallback.json", "pinned legacy fallback rows")
	out := flag.String("out", filepath.Join("internal", "usage", "model-prices.json"), "output path for the generated bundled catalog")
	rules := flag.String("rules", "internal/usage/price-rules-v2.json", "official tariff rules")
	previous := flag.String("previous-bundle", "", "previous generated catalog to check when refreshing the snapshot")
	check := flag.Bool("check", false, "check the generated catalog without writing it")
	flag.Parse()
	if err := runModelsDev(*snapshot, *retrieved, *out, *rules, *fallback, *previous, *check); err != nil {
		fmt.Fprintln(os.Stderr, "genprices:", err)
		os.Exit(1)
	}
}

func runModelsDev(snapshot, retrieved, out, rulesPath, fallbackPath, previousPath string, check bool) error {
	at, err := time.Parse(time.RFC3339Nano, retrieved)
	if err != nil {
		return err
	}
	data, err := usage.ReadModelsDevSnapshot(snapshot)
	if err != nil {
		return err
	}
	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return err
	}
	fallback, err := os.ReadFile(fallbackPath)
	if err != nil {
		return err
	}
	result, err := usage.GenerateModelsDevBundle(data, rules, fallback, at)
	if err != nil {
		return err
	}
	if previousPath != "" {
		previous, err := os.ReadFile(previousPath)
		if err != nil {
			return err
		}
		if err := usage.CheckCatalogRefresh(previous, result); err != nil {
			return err
		}
	}
	if check {
		existing, err := os.ReadFile(out)
		if err != nil {
			return err
		}
		if !bytes.Equal(existing, result) {
			return fmt.Errorf("%s differs from the pinned snapshot generation", out)
		}
		return nil
	}
	return os.WriteFile(out, result, 0644)
}
