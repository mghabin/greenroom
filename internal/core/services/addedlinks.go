package services

import (
	"maps"
	"slices"
	"sync"
	"time"
)

// maxAddedLinks bounds what tools can add through deep linking. Past it, the
// oldest additions go first, as the event log drops its oldest exchanges.
const maxAddedLinks = 1000

// AddedLink is a content item a tool added to a context through deep linking
// (DL-03): a resource link, which members can launch, or a link.
type AddedLink struct {
	// Type is ItemResourceLink or ItemLink.
	Type string `json:"type"`
	// ID is the resource link ID Greenroom gave a resource link. A link has none.
	ID      string `json:"id,omitempty"`
	Context string `json:"context"`
	Tool    string `json:"tool"`
	// Deployment is the deployment of the deep linking request. Launches of
	// the resource link use it unless they name another.
	Deployment string `json:"deployment"`
	Title      string `json:"title"`
	Text       string `json:"text,omitempty"`
	// URL is a link's address, or the launch URL a resource link has of its
	// own. A resource link without one launches at the tool's launch URL.
	URL    string            `json:"url,omitempty"`
	Custom map[string]string `json:"custom,omitempty"`
	// LineItem is the URL of the line item declared with a resource link,
	// and ScoreMaximum the most points it gives.
	LineItem     string  `json:"line_item,omitempty"`
	ScoreMaximum float64 `json:"score_maximum,omitempty"`
	// Exchange is the deep linking exchange that added it.
	Exchange string    `json:"exchange"`
	Added    time.Time `json:"added"`
}

// AddedLinks holds what tools added to contexts through deep linking; the
// scenario's own links are not in it. A nil *AddedLinks holds nothing. It is
// safe for concurrent use.
type AddedLinks struct {
	mu    sync.Mutex
	links []AddedLink
	limit int
}

// NewAddedLinks returns an empty store.
func NewAddedLinks() *AddedLinks { return &AddedLinks{limit: maxAddedLinks} }

// Add stores a link. When the store is full, the oldest link goes.
func (a *AddedLinks) Add(l AddedLink) {
	l.Custom = maps.Clone(l.Custom)
	a.mu.Lock()
	defer a.mu.Unlock()
	if over := len(a.links) + 1 - a.limit; over > 0 {
		a.links = slices.Delete(a.links, 0, over)
	}
	a.links = append(a.links, l)
}

// ResourceLink finds a resource link a tool added to a context.
func (a *AddedLinks) ResourceLink(context, id string) (AddedLink, bool) {
	if a == nil || id == "" {
		return AddedLink{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, l := range a.links {
		if l.Type == ItemResourceLink && l.Context == context && l.ID == id {
			return l, true
		}
	}
	return AddedLink{}, false
}

// In returns what tools added to a context, oldest first.
func (a *AddedLinks) In(context string) []AddedLink {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []AddedLink
	for _, l := range a.links {
		if l.Context == context {
			out = append(out, l)
		}
	}
	return out
}
