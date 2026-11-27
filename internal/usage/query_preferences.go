package usage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"
	"time"

	"runix/internal/launchable"
	"runix/internal/querykey"
)

const (
	queryHalfLifeMS  = int64(30 * 24 * time.Hour / time.Millisecond)
	queryRetentionMS = int64(180 * 24 * time.Hour / time.Millisecond)
	maxQueryPairs    = 10000
	maxPairsPerQuery = 8
)

const createQueryPreferences = `CREATE TABLE query_preferences (
	query_digest BLOB NOT NULL CHECK(length(query_digest)=32),
	provider_id TEXT NOT NULL CHECK(length(provider_id)>0),
	item_id TEXT NOT NULL CHECK(length(item_id)>0),
	strength REAL NOT NULL CHECK(strength>=0 AND strength<=4),
	reference_ms INTEGER NOT NULL,
	last_selection_ms INTEGER NOT NULL,
	PRIMARY KEY(query_digest,provider_id,item_id)
) STRICT`

type QueryPreference struct {
	Strength        float64
	ReferenceMS     int64
	LastSelectionMS int64
}
type QuerySelection struct {
	Key      querykey.Key
	Identity launchable.Identity
	TimeMS   int64
}
type queryPair struct {
	key   querykey.Key
	id    launchable.Identity
	value QueryPreference
}

// QueryPreferences is an immutable committed snapshot.
type QueryPreferences struct {
	values map[querykey.Key]map[launchable.Identity]QueryPreference
	count  int
}

func (p *QueryPreferences) Len() int {
	if p == nil {
		return 0
	}
	return p.count
}

func (p *QueryPreferences) Lookup(key querykey.Key, id launchable.Identity) (QueryPreference, bool) {
	if p == nil {
		return QueryPreference{}, false
	}
	v, ok := p.values[key][id]
	return v, ok
}

func (v QueryPreference) Effective(nowMS int64) float64 {
	if v.Strength <= 0 {
		return 0
	}
	elapsed := float64(nowMS) - float64(v.ReferenceMS)
	if elapsed < 0 {
		elapsed = 0
	}
	return v.Strength * math.Exp2(-elapsed/float64(queryHalfLifeMS))
}

func validateQuerySchema(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_schema WHERE name='query_preferences' AND type='table'",
	).Scan(&definition); err != nil {
		return err
	}
	if definition != createQueryPreferences {
		return errors.New("state database has an incompatible query_preferences table")
	}
	_, err := loadQueryPreferences(ctx, tx)
	return err
}

func loadQueryPreferences(ctx context.Context, q queryer) (values *QueryPreferences, err error) {
	rows, err := q.QueryContext(ctx,
		"SELECT query_digest,provider_id,item_id,strength,reference_ms,last_selection_ms FROM query_preferences")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values = &QueryPreferences{values: make(map[querykey.Key]map[launchable.Identity]QueryPreference)}
	for rows.Next() {
		var raw []byte
		var id launchable.Identity
		var value QueryPreference
		if err = rows.Scan(&raw, &id.ProviderID, &id.ItemID,
			&value.Strength, &value.ReferenceMS, &value.LastSelectionMS); err != nil {
			return nil, err
		}
		if len(raw) != len(querykey.Key{}) || !validIdentity(id) ||
			math.IsNaN(value.Strength) || math.IsInf(value.Strength, 0) ||
			value.Strength < 0 || value.Strength > 4 || value.LastSelectionMS > value.ReferenceMS {
			return nil, errors.New("state database contains invalid query preference")
		}
		var key querykey.Key
		copy(key[:], raw)
		if !key.Valid() {
			return nil, errors.New("state database contains invalid query digest")
		}
		if values.values[key] == nil {
			values.values[key] = make(map[launchable.Identity]QueryPreference)
		}
		if _, exists := values.values[key][id]; exists {
			return nil, errors.New("state database contains duplicate query preference")
		}
		values.values[key][id] = value
		values.count++
	}
	return values, rows.Err()
}

func (s *Store) LoadQueryPreferences(ctx context.Context, nowMS int64) (values *QueryPreferences, err error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if acquireErr := s.acquire(ctx); acquireErr != nil {
		return nil, acquireErr
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			if rollbackErr := tx.Rollback(); !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	if err = pruneQueryPreferences(ctx, tx, nowMS, nil); err != nil {
		return nil, err
	}
	values, err = loadQueryPreferences(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return values, nil
}

func (s *Store) SelectQueryPreference(ctx context.Context, event QuerySelection) (*QueryPreferences, error) {
	if !event.Key.Valid() || !validIdentity(event.Identity) {
		return nil, errors.New("query preference needs a valid key and identity")
	}
	return s.mutateQueryPreferences(ctx, &event, func(tx *sql.Tx) error {
		return selectQueryPreference(ctx, tx, event)
	})
}

func (s *Store) DeleteQueryPreferences(ctx context.Context, id launchable.Identity) (*QueryPreferences, error) {
	if !validIdentity(id) {
		return nil, errors.New("query preference deletion needs a valid identity")
	}
	return s.mutateQueryPreferences(ctx, nil, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM query_preferences WHERE provider_id=? AND item_id=?",
			id.ProviderID, id.ItemID)
		return err
	})
}

func (s *Store) ClearQueryPreferences(ctx context.Context) (*QueryPreferences, error) {
	return s.mutateQueryPreferences(ctx, nil, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM query_preferences")
		return err
	})
}

func (s *Store) mutateQueryPreferences(
	ctx context.Context, selected *QuerySelection, mutate func(*sql.Tx) error,
) (values *QueryPreferences, err error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if acquireErr := s.acquire(ctx); acquireErr != nil {
		return nil, acquireErr
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			if rollbackErr := tx.Rollback(); !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	if err = mutate(tx); err != nil {
		return nil, err
	}
	if selected == nil {
		now := time.Now().UnixMilli()
		if err = pruneQueryPreferences(ctx, tx, now, nil); err != nil {
			return nil, err
		}
	}
	values, err = loadQueryPreferences(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return values, nil
}

func selectQueryPreference(ctx context.Context, tx *sql.Tx, event QuerySelection) error {
	var reference sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		"SELECT MAX(reference_ms) FROM query_preferences WHERE query_digest=?", event.Key[:],
	).Scan(&reference); err != nil {
		return err
	}
	ref := event.TimeMS
	if reference.Valid && reference.Int64 > ref {
		ref = reference.Int64
	}
	var old QueryPreference
	err := tx.QueryRowContext(ctx,
		"SELECT strength,reference_ms,last_selection_ms FROM query_preferences "+
			"WHERE query_digest=? AND provider_id=? AND item_id=?",
		event.Key[:], event.Identity.ProviderID, event.Identity.ItemID,
	).Scan(&old.Strength, &old.ReferenceMS, &old.LastSelectionMS)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	effective := old.Effective(ref)
	if errors.Is(err, sql.ErrNoRows) {
		effective = 0
	}
	age := float64(ref) - float64(event.TimeMS)
	strength := math.Min(4, effective+math.Exp2(-age/float64(queryHalfLifeMS)))
	// The selected event contributes at captured event time, even when reference time is monotonic.
	selectedRef := ref
	if errors.Is(err, sql.ErrNoRows) {
		selectedRef = event.TimeMS
	}
	last := event.TimeMS
	if !errors.Is(err, sql.ErrNoRows) && old.LastSelectionMS > last {
		last = old.LastSelectionMS
	}
	if _, err = tx.ExecContext(ctx,
		"INSERT INTO query_preferences VALUES(?,?,?,?,?,?) "+
			"ON CONFLICT(query_digest,provider_id,item_id) DO UPDATE SET "+
			"strength=excluded.strength,reference_ms=excluded.reference_ms,"+
			"last_selection_ms=excluded.last_selection_ms",
		event.Key[:], event.Identity.ProviderID, event.Identity.ItemID, strength, selectedRef, last,
	); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx,
		"SELECT provider_id,item_id,strength,reference_ms,last_selection_ms FROM query_preferences "+
			"WHERE query_digest=? AND NOT(provider_id=? AND item_id=?)",
		event.Key[:], event.Identity.ProviderID, event.Identity.ItemID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type competitor struct {
		id launchable.Identity
		v  QueryPreference
	}
	list := []competitor{}
	for rows.Next() {
		var c competitor
		if err = rows.Scan(&c.id.ProviderID, &c.id.ItemID,
			&c.v.Strength, &c.v.ReferenceMS, &c.v.LastSelectionMS); err != nil {
			rows.Close()
			return err
		}
		c.v.Strength = c.v.Effective(ref) * .65
		c.v.ReferenceMS = ref
		list = append(list, c)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, c := range list {
		if _, err = tx.ExecContext(ctx,
			"UPDATE query_preferences SET strength=?,reference_ms=? "+
				"WHERE query_digest=? AND provider_id=? AND item_id=?",
			c.v.Strength, c.v.ReferenceMS, event.Key[:], c.id.ProviderID, c.id.ItemID,
		); err != nil {
			return err
		}
	}
	return pruneQueryPreferences(ctx, tx, ref, &event)
}

func pruneQueryPreferences(ctx context.Context, tx *sql.Tx, now int64, selected *QuerySelection) error {
	rows, err := tx.QueryContext(ctx,
		"SELECT query_digest,provider_id,item_id,strength,reference_ms,last_selection_ms FROM query_preferences")
	if err != nil {
		return err
	}
	var pairs []queryPair
	for rows.Next() {
		var raw []byte
		var pair queryPair
		if err = rows.Scan(&raw, &pair.id.ProviderID, &pair.id.ItemID,
			&pair.value.Strength, &pair.value.ReferenceMS, &pair.value.LastSelectionMS); err != nil {
			rows.Close()
			return err
		}
		if len(raw) != len(querykey.Key{}) || !validIdentity(pair.id) ||
			math.IsNaN(pair.value.Strength) || math.IsInf(pair.value.Strength, 0) ||
			pair.value.Strength < 0 || pair.value.Strength > 4 || pair.value.LastSelectionMS > pair.value.ReferenceMS {
			rows.Close()
			return errors.New("state database contains invalid query preference")
		}
		copy(pair.key[:], raw)
		if !pair.key.Valid() {
			rows.Close()
			return errors.New("state database contains invalid query digest")
		}
		pairs = append(pairs, pair)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	keep := make(map[querykey.Key]map[launchable.Identity]bool)
	for _, p := range pairs {
		elapsed := float64(now) - float64(p.value.LastSelectionMS)
		if elapsed <= float64(queryRetentionMS) ||
			selected != nil && p.key == selected.Key && p.id == selected.Identity {
			if keep[p.key] == nil {
				keep[p.key] = make(map[launchable.Identity]bool)
			}
			keep[p.key][p.id] = true
		}
	}
	count := 0
	for _, p := range pairs {
		if keep[p.key][p.id] {
			count++
		} else if _, err = tx.ExecContext(ctx,
			"DELETE FROM query_preferences WHERE query_digest=? AND provider_id=? AND item_id=?",
			p.key[:], p.id.ProviderID, p.id.ItemID,
		); err != nil {
			return err
		}
	}
	groups := make(map[querykey.Key][]queryPair)
	for _, p := range pairs {
		if keep[p.key][p.id] {
			groups[p.key] = append(groups[p.key], p)
		}
	}
	for key, group := range groups {
		if len(group) <= maxPairsPerQuery {
			continue
		}
		sort.Slice(group, func(i, j int) bool { return weaker(group[i], group[j], now) })
		remove := len(group) - maxPairsPerQuery
		for _, p := range group {
			if remove == 0 {
				break
			}
			if selected != nil && p.key == selected.Key && p.id == selected.Identity {
				continue
			}
			if _, err = tx.ExecContext(ctx,
				"DELETE FROM query_preferences WHERE query_digest=? AND provider_id=? AND item_id=?",
				key[:], p.id.ProviderID, p.id.ItemID,
			); err != nil {
				return err
			}
			keep[key][p.id] = false
			count--
			remove--
		}
	}
	if count > maxQueryPairs {
		sort.Slice(pairs, func(i, j int) bool { return weaker(pairs[i], pairs[j], now) })
		for _, p := range pairs {
			if count <= maxQueryPairs {
				break
			}
			if !keep[p.key][p.id] || selected != nil && p.key == selected.Key && p.id == selected.Identity {
				continue
			}
			if _, err = tx.ExecContext(ctx,
				"DELETE FROM query_preferences WHERE query_digest=? AND provider_id=? AND item_id=?",
				p.key[:], p.id.ProviderID, p.id.ItemID,
			); err != nil {
				return err
			}
			keep[p.key][p.id] = false
			count--
		}
	}
	return nil
}

func weaker(a, b queryPair, now int64) bool {
	ea, eb := a.value.Effective(now), b.value.Effective(now)
	if ea != eb {
		return ea < eb
	}
	if a.value.LastSelectionMS != b.value.LastSelectionMS {
		return a.value.LastSelectionMS < b.value.LastSelectionMS
	}
	if a.key != b.key {
		return bytes.Compare(a.key[:], b.key[:]) < 0
	}
	if a.id.ProviderID != b.id.ProviderID {
		return a.id.ProviderID < b.id.ProviderID
	}
	return a.id.ItemID < b.id.ItemID
}
