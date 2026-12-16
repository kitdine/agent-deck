//go:build pricingacceptance

package usage

import "slices"

const AcceptanceCredentialField = "agentdeck_acceptance_credential"

type acceptanceCredentialCursor struct {
	FixtureChannel string `json:"acceptance_channel,omitempty"`
}

func (c *acceptanceCredentialCursor) observeAcceptanceCredential(settings map[string]any) {
	channel := stringValue(settings, AcceptanceCredentialField)
	c.FixtureChannel = ""
	if slices.Contains(identityChannelOrder, channel) {
		c.FixtureChannel = channel
	}
}

func (c acceptanceCredentialCursor) acceptanceChannel() string { return c.FixtureChannel }

// InstallPricingAcceptanceIdentities loads the document read by the CLI from
// its validated isolation home. The built-in loader and resolver remain shared.
func InstallPricingAcceptanceIdentities(document []byte) (restore func(), err error) {
	table, err := DecodeModelIdentities(document)
	if err != nil {
		return nil, err
	}
	return setModelIdentities(table), nil
}
