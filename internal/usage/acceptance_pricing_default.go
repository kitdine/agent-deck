//go:build !pricingacceptance

package usage

type acceptanceCredentialCursor struct{}

func (*acceptanceCredentialCursor) observeAcceptanceCredential(map[string]any) {}
func (acceptanceCredentialCursor) acceptanceChannel() string                   { return "" }
