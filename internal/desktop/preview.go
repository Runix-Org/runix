package desktop

import "fmt"

// Preview captures the current visible desktop record without launching it.
// Generation and visibility are checked under the publication lock.
func (p *Provider) Preview(itemID string, generation uint64) (Record, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.current == nil || p.current.Generation() != generation {
		return Record{}, fmt.Errorf("desktop application selection is stale")
	}
	record, exists := p.current.Lookup(itemID)
	if !exists || !record.Visible || !record.Valid {
		return Record{}, fmt.Errorf("desktop application is no longer visible")
	}
	return record, nil
}
