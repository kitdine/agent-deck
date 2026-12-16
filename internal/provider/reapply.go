package provider

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"

	toml "github.com/pelletier/go-toml/v2"
)

// ReapplySelection returns the `provider use` arguments that write client's
// recorded selection again. ok is false when there is no selection, or when
// those arguments would be refused: the client configuration cannot be read or
// parsed, the provider, its client binding, its credential or its wrapper is
// gone, or the credential cannot be used.
func (s Service) ReapplySelection(ctx context.Context, client Client) ([]string, bool, error) {
	snapshot, err := s.Store.CurrentProviderSnapshot(ctx, string(client))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	// A switch edits an existing configuration file; it does not create one.
	if !s.configReadable(client) {
		return nil, false, nil
	}
	definition, err := s.Show(ctx, snapshot.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if snapshot.ViaWrapper && definition.Definition.WrapperURL == "" {
		return nil, false, nil
	}
	args := []string{"provider", "use", snapshot.Name, "--client", string(client)}
	if !snapshot.Official {
		supported := false
		for _, mapping := range definition.Definition.Clients {
			supported = supported || mapping.Client == string(client)
		}
		credentials, err := s.ListCredentials(ctx, snapshot.Name, string(client))
		if err != nil {
			return nil, false, err
		}
		usable := 0
		for _, credential := range credentials {
			if snapshot.Credential == "" || credential.Name == snapshot.Credential {
				if !credential.Present {
					return nil, false, nil
				}
				usable++
			}
		}
		if !supported || usable != 1 || !s.CanStoreCredential(ctx) {
			return nil, false, nil
		}
		if snapshot.Credential != "" {
			args = append(args, "--credential", snapshot.Credential)
		}
	}
	if snapshot.ViaWrapper {
		args = append(args, "--via")
	}
	return args, true, nil
}

// configReadable reports whether client's default configuration file exists and
// parses.
func (s Service) configReadable(client Client) bool {
	path, err := defaultConfigPath(s.Home, client)
	if err != nil {
		return false
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var document map[string]any
	if client == ClientCodex {
		return toml.Unmarshal(contents, &document) == nil
	}
	return json.Unmarshal(contents, &document) == nil
}
