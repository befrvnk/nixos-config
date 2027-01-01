package hermidashboard

import (
	"context"
	"html/template"
	"net/http"
	"strings"
)

// Widget represents a self-contained dashboard section with its own lifecycle,
// data collection, visibility predicate, template partial, and optional HTTP routes.
type Widget interface {
	ID() string
	Title() string
	SectionID() string
	HeadingID() string
	TemplateName() string
	Visible(data pageData) bool
	Start(ctx context.Context)
	Collect(ctx context.Context, snap *Snapshot)
	RegisterRoutes(mux *http.ServeMux)
}

// RenderedSection carries one pre-rendered widget section into web/index.html.
type RenderedSection struct {
	ID        string
	SectionID string
	HeadingID string
	Hash      string
	Visible   bool
	HTML      template.HTML
}

// WidgetRegistry maintains the ordered list of enabled dashboard widgets.
type WidgetRegistry struct {
	widgets []Widget
	byID    map[string]Widget
}

// NewWidgetRegistry filters disabled widgets, applies layout.Order first, and
// appends any remaining enabled widgets in their default registration order.
func NewWidgetRegistry(all []Widget, layout *LayoutConfig) *WidgetRegistry {
	disabled := make(map[string]bool)
	var order []string
	if layout != nil {
		for _, id := range layout.Disabled {
			norm := strings.ToLower(strings.TrimSpace(id))
			if norm != "" {
				disabled[norm] = true
			}
		}
		order = layout.Order
	}

	available := make(map[string]Widget, len(all))
	for _, w := range all {
		id := strings.ToLower(strings.TrimSpace(w.ID()))
		if disabled[id] {
			continue
		}
		available[id] = w
	}

	ordered := make([]Widget, 0, len(available))
	added := make(map[string]bool, len(available))
	for _, rawID := range order {
		id := strings.ToLower(strings.TrimSpace(rawID))
		if w, ok := available[id]; ok && !added[id] {
			ordered = append(ordered, w)
			added[id] = true
		}
	}
	for _, w := range all {
		id := strings.ToLower(strings.TrimSpace(w.ID()))
		if disabled[id] || added[id] {
			continue
		}
		ordered = append(ordered, w)
		added[id] = true
	}

	return &WidgetRegistry{
		widgets: ordered,
		byID:    available,
	}
}

// Widgets returns the enabled widgets in display order.
func (r *WidgetRegistry) Widgets() []Widget {
	if r == nil {
		return nil
	}
	return r.widgets
}

// ByID looks up an enabled widget by ID.
func (r *WidgetRegistry) ByID(id string) (Widget, bool) {
	if r == nil {
		return nil, false
	}
	w, ok := r.byID[strings.ToLower(strings.TrimSpace(id))]
	return w, ok
}
