// Package choices provides a Qt-free, bounded catalog for searchable choices.
package choices

import (
	"context"
	"slices"
	"strings"

	"runix/internal/search"
)

// Item is one selectable catalog row. ID is stable across catalog generations.
type Item struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Code        string   `json:"code"`
	Group       string   `json:"group"`
	Reason      string   `json:"reason"`
	Description string   `json:"description,omitempty"`
	Terms       []string `json:"terms,omitempty"`
	Available   bool     `json:"available"`
}

// Catalog owns a defensive copy of its source rows and immutable search index.
// Calls are intended to be serialized by the GUI owner thread.
type Catalog struct {
	items      []Item
	index      *search.Index
	generation uint64
}

func New(items []Item) *Catalog {
	catalog := &Catalog{}
	catalog.Replace(items)
	return catalog
}

// Replace installs a new snapshot and advances its generation.
func (c *Catalog) Replace(items []Item) {
	if c == nil {
		return
	}
	c.items = cloneItems(items)
	c.generation++
	c.index = buildIndex(c.items)
}

func cloneItems(items []Item) []Item {
	copyItems := make([]Item, len(items))
	for n, item := range items {
		copyItems[n] = item
		copyItems[n].Terms = slices.Clone(item.Terms)
	}
	return copyItems
}

func buildIndex(items []Item) *search.Index {
	policy := search.DefaultPolicy()
	policy.ResultLimit = max(1, len(items))
	policy.LayoutEnabled = false
	policy.Typo.Enabled = false
	records := make([]search.Record, len(items))
	for n, item := range items {
		fields := make([]search.Field, 0, len(item.Terms)+2)
		fields = append(fields, search.Field{Kind: search.FieldName, Value: item.Name})
		if item.Code != "" {
			fields = append(fields, search.Field{Kind: search.FieldName, Value: item.Code})
		}
		for _, term := range item.Terms {
			fields = append(fields, search.Field{Kind: search.FieldName, Value: term})
		}
		records[n] = search.Record{ID: item.ID, Title: item.Name, Fields: fields}
	}
	return search.NewIndex(records, policy)
}

// Generation returns the current catalog generation.
func (c *Catalog) Generation() uint64 {
	if c == nil {
		return 0
	}
	return c.generation
}

// Filter returns matching rows without changing the catalog or committing a choice.
// Empty queries preserve the declared catalog order, including group priority.
func (c *Catalog) Filter(query string) []Item {
	if c == nil {
		return nil
	}
	if strings.TrimSpace(query) == "" {
		return cloneItems(c.items)
	}
	matches := c.index.Search(context.Background(), query)
	matched := make(map[string]struct{}, len(matches))
	for _, match := range matches {
		matched[match.ID] = struct{}{}
	}
	rows := make([]Item, 0, len(matches))
	for _, item := range c.items {
		if _, ok := matched[item.ID]; ok {
			item.Terms = slices.Clone(item.Terms)
			rows = append(rows, item)
		}
	}
	return rows
}

// Accept returns a currently available item only when its generation is current.
func (c *Catalog) Accept(id string, generation uint64) (Item, bool) {
	if c == nil || generation != c.generation {
		return Item{}, false
	}
	for _, item := range c.items {
		if item.ID == id {
			if !item.Available {
				return Item{}, false
			}
			item.Terms = slices.Clone(item.Terms)
			return item, true
		}
	}
	return Item{}, false
}
