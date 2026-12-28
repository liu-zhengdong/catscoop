package store

import "time"

// UpsertCustomMetrics stores custom probe or external pushed metrics for a repo commit SHA.
func (s *Store) UpsertCustomMetrics(repoID, sha string, ts int64, values map[string]float64) error {
	if repoID == "" || sha == "" || len(values) == 0 {
		return nil
	}
	if ts == 0 {
		ts = time.Now().Unix()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO custom_metrics (repo_id, sha, key, value, ts) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range values {
		if k == "" {
			continue
		}
		if _, err := stmt.Exec(repoID, sha, k, v, ts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListCustomMetrics returns custom metrics grouped by full and short commit SHA.
func (s *Store) ListCustomMetrics(repoID string) (map[string]map[string]float64, error) {
	rows, err := s.db.Query(`SELECT sha, key, value FROM custom_metrics WHERE repo_id=?`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]float64{}
	add := func(sha, k string, v float64) {
		m := out[sha]
		if m == nil {
			m = map[string]float64{}
			out[sha] = m
		}
		m[k] = v
	}
	for rows.Next() {
		var sha, k string
		var v float64
		if err := rows.Scan(&sha, &k, &v); err != nil {
			return nil, err
		}
		add(sha, k, v)
		if len(sha) >= 7 {
			add(sha[:7], k, v)
		}
	}
	return out, rows.Err()
}
