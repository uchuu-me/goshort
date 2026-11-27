package preview

import (
	"context"

	"github.com/anIcedAntFA/goshort/internal/shortener"
)

var _ shortener.PreviewFetcher = (*GatedFetcher)(nil)

// GatedFetcher wraps another fetcher and checks Enabled on every call.
// It lets the admin panel switch link previews at runtime without restarting.
type GatedFetcher struct {
	Enabled func() bool
	Next    shortener.PreviewFetcher
}

// Fetch delegates to Next only when previews are enabled.
func (g GatedFetcher) Fetch(ctx context.Context, rawURL string) (title, description string, err error) {
	if g.Enabled != nil && !g.Enabled() {
		return "", "", nil
	}
	if g.Next == nil {
		return "", "", nil
	}
	return g.Next.Fetch(ctx, rawURL)
}
