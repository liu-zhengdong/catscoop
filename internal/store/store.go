package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
)

type RepoRecord struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Path          string          `json:"path"`
	DefaultBranch string          `json:"defaultBranch"`
	Langs         []string        `json:"langs"`
	HeadSHA       string          `json:"headSha"`
	CommitCount   int             `json:"commitCount"`
	Latest        json.RawMessage `json:"latest,omitempty"`
	Sparkline     []float64       `json:"sparkline,omitempty"`
	UpdatedAt     int64           `json:"updatedAt"`
	ScanStatus    string          `json:"scanStatus"`
	ScanError     string          `json:"scanError,omitempty"`
	BrandTitle    string          `json:"brandTitle,omitempty"`
	IconPath      string          `json:"-"`
	IconURL       string          `json:"iconUrl,omitempty"`
	RepoURL       string          `json:"repoUrl,omitempty"`
}

type CommitRow struct {
	Seq          int           `json:"i"`
	SHA          string        `json:"hash"`
	ShortSHA     string        `json:"h"`
	TS           int64         `json:"ts"`
	AuthorID     string        `json:"a"`
	AuthorName   string        `json:"authorName"`
	AuthorEmail  string        `json:"authorEmail,omitempty"`
	Subject      string        `json:"s"`
	AddLines     int           `json:"add"`
	DelLines     int           `json:"del"`
	BizNet       int           `json:"bizNet"`
	FilesChanged int           `json:"files"`
	IsFix        bool          `json:"isFix"`
	Metrics      CommitMetrics `json:"m"`
}

type CommitMetrics struct {
	Complexity         float64            `json:"complexity"`
	Surface            int                `json:"surface"`
	Routes             int                `json:"routes"`
	Tables             int                `json:"tables"`
	Branches           int                `json:"branches"`
	DepEdges           int                `json:"depEdges"`
	BizLOC             int                `json:"bizLoc"`
	TestLOC            int                `json:"testLoc"`
	TotalLOC           int                `json:"totalLoc"`
	TestCases          int                `json:"testCases"`
	TestRatio          float64            `json:"testRatio"`
	WeightedFileLOC    int                `json:"wFileLoc"`
	MonolithFiles      int                `json:"bigFiles"`
	LongFuncs          int                `json:"longFuncs"`
	NetCouplingEdges   int                `json:"couplingEdges"`
	CycleNodes         int                `json:"cycleNodes"`
	CycleRate          float64            `json:"cycleRate"`
	HardFindings       int                `json:"hardFindings"`
	WarnFindings       int                `json:"warnFindings"`
	DebtMarkers        int                `json:"debtMarkers"`
	TestSkips          int                `json:"testSkips"`
	DupLines           int                `json:"dupLines"`
	DupRate            float64            `json:"dupRate"`
	SharedStateSpread  int                `json:"sharedStateSpread,omitempty"`
	MaxStateFileSpread int                `json:"maxStateFileSpread,omitempty"`
	MaxHostFileSpread  int                `json:"maxHostFileSpread,omitempty"`
	BootKB             float64            `json:"bootKB"`
	WsKB               float64            `json:"wsKB"`
	CogTokK            float64            `json:"cogTokK"`
	Mass20             int                `json:"mass20"`
	ChurnRate          float64            `json:"churnRate"`
	ReworkRate         float64            `json:"reworkRate"`
	AdrChanged         bool               `json:"adrChanged,omitempty"`
	AdrChanges20       int                `json:"adrChanges20"`
	InnerFixes         int                `json:"innerFixes,omitempty"`
	CISec              *float64           `json:"ciSec,omitempty"`
	CIConclusion       string             `json:"ciConclusion,omitempty"`
	CIRunID            int64              `json:"ciRunId,omitempty"`
	LangTests          map[string]int     `json:"langTests,omitempty"`
	Custom             map[string]float64 `json:"custom,omitempty"`
}

type BenchMetric struct {
	NsPerOp     float64 `json:"ns,omitempty"`
	BytesPerOp  float64 `json:"bytes,omitempty"`
	AllocsPerOp float64 `json:"allocs,omitempty"`
	Value       float64 `json:"val,omitempty"`
	Unit        string  `json:"unit,omitempty"`
}

type BenchRecord struct {
	RepoID  string                 `json:"repoId,omitempty"`
	SHA     string                 `json:"hash"`
	FullSHA string                 `json:"fullHash,omitempty"`
	Tag     string                 `json:"tag,omitempty"`
	TS      int64                  `json:"ts"`
	Msg     string                 `json:"msg,omitempty"`
	Env     string                 `json:"env,omitempty"`
	Go      map[string]BenchMetric `json:"go,omitempty"`
	Web     map[string]float64     `json:"web,omitempty"`
	Custom  map[string]BenchMetric `json:"custom,omitempty"`
}

type CIRecord struct {
	RepoID      string          `json:"repoId,omitempty"`
	SHA         string          `json:"sha"`
	RunID       int64           `json:"runId"`
	Conclusion  string          `json:"conclusion"`
	DurationSec float64         `json:"durationSec"`
	TestPassed  int             `json:"testPassed,omitempty"`
	TestSkipped int             `json:"testSkipped,omitempty"`
	Details     json.RawMessage `json:"details,omitempty"`
	TS          int64           `json:"ts"`
}

type RepoSnapshot struct {
	RepoID        string
	HeadSHA       string
	OuterTopology json.RawMessage
	Hotspots      json.RawMessage
	Findings      json.RawMessage
	Monoliths     json.RawMessage
	Duplicates    json.RawMessage
	Authors       json.RawMessage
	Subsystems    json.RawMessage
	Evo           json.RawMessage
	Summary       json.RawMessage
	UpdatedAt     int64
}

type Store struct {
	db *sql.DB
}

func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(30000)&_pragma=foreign_keys(ON)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func migrate(db *sql.DB) error {
	schema := `
CREATE TABLE IF NOT EXISTS repos (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	path TEXT NOT NULL UNIQUE,
	default_branch TEXT NOT NULL DEFAULT 'main',
	langs_json TEXT NOT NULL DEFAULT '[]',
	head_sha TEXT NOT NULL DEFAULT '',
	commit_count INTEGER NOT NULL DEFAULT 0,
	latest_json TEXT NOT NULL DEFAULT '{}',
	sparkline_json TEXT NOT NULL DEFAULT '[]',
	updated_at INTEGER NOT NULL DEFAULT 0,
	scan_status TEXT NOT NULL DEFAULT 'idle',
	scan_error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS blob_ir (
	analyzer_ver INTEGER NOT NULL,
	blob_sha TEXT NOT NULL,
	rel_path TEXT NOT NULL,
	ir_json BLOB NOT NULL,
	PRIMARY KEY (analyzer_ver, blob_sha, rel_path)
);

CREATE TABLE IF NOT EXISTS commits (
	repo_id TEXT NOT NULL,
	seq INTEGER NOT NULL,
	sha TEXT NOT NULL,
	ts INTEGER NOT NULL,
	author_id TEXT NOT NULL,
	author_name TEXT NOT NULL,
	author_email TEXT NOT NULL DEFAULT '',
	subject TEXT NOT NULL,
	add_lines INTEGER NOT NULL DEFAULT 0,
	del_lines INTEGER NOT NULL DEFAULT 0,
	biz_net INTEGER NOT NULL DEFAULT 0,
	files_changed INTEGER NOT NULL DEFAULT 0,
	is_fix INTEGER NOT NULL DEFAULT 0,
	metrics_json TEXT NOT NULL,
	PRIMARY KEY (repo_id, seq),
	FOREIGN KEY (repo_id) REFERENCES repos(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_commits_repo_sha ON commits(repo_id, sha);

CREATE TABLE IF NOT EXISTS repo_snapshots (
	repo_id TEXT PRIMARY KEY,
	head_sha TEXT NOT NULL,
	outer_topology_json BLOB NOT NULL,
	hotspots_json BLOB NOT NULL,
	findings_json BLOB NOT NULL,
	monoliths_json BLOB NOT NULL,
	duplicates_json BLOB NOT NULL,
	authors_json BLOB NOT NULL,
	subsystems_json BLOB NOT NULL DEFAULT '[]',
	evo_json BLOB NOT NULL DEFAULT '{}',
	summary_json BLOB NOT NULL,
	updated_at INTEGER NOT NULL,
	FOREIGN KEY (repo_id) REFERENCES repos(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS repo_inner_topology (
	repo_id TEXT NOT NULL,
	module_id TEXT NOT NULL,
	inner_json BLOB NOT NULL,
	PRIMARY KEY (repo_id, module_id),
	FOREIGN KEY (repo_id) REFERENCES repos(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS bench_runs (
	repo_id TEXT NOT NULL,
	sha TEXT NOT NULL,
	ts INTEGER NOT NULL,
	record_json BLOB NOT NULL,
	PRIMARY KEY (repo_id, sha),
	FOREIGN KEY (repo_id) REFERENCES repos(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_bench_runs_repo_ts ON bench_runs(repo_id, ts);

CREATE TABLE IF NOT EXISTS ci_runs (
	repo_id TEXT NOT NULL,
	sha TEXT NOT NULL,
	run_id INTEGER NOT NULL DEFAULT 0,
	conclusion TEXT NOT NULL DEFAULT '',
	duration_sec REAL NOT NULL DEFAULT 0,
	test_passed INTEGER NOT NULL DEFAULT 0,
	test_skipped INTEGER NOT NULL DEFAULT 0,
	details_json BLOB NOT NULL DEFAULT '{}',
	ts INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (repo_id, sha),
	FOREIGN KEY (repo_id) REFERENCES repos(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS custom_metrics (
	repo_id TEXT NOT NULL,
	sha TEXT NOT NULL,
	key TEXT NOT NULL,
	value REAL NOT NULL,
	ts INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (repo_id, sha, key),
	FOREIGN KEY (repo_id) REFERENCES repos(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_custom_metrics_repo_sha ON custom_metrics(repo_id, sha);
`
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	// Backwards-compatible column additions for existing local DBs.
	for _, alter := range []string{
		`ALTER TABLE repo_snapshots ADD COLUMN subsystems_json BLOB NOT NULL DEFAULT '[]'`,
		`ALTER TABLE repo_snapshots ADD COLUMN evo_json BLOB NOT NULL DEFAULT '{}'`,
		`ALTER TABLE repos ADD COLUMN brand_title TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE repos ADD COLUMN icon_path TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE repos ADD COLUMN repo_url TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = db.Exec(alter)
	}
	return nil
}

func (s *Store) UpsertRepo(r RepoRecord) error {
	langsB, _ := json.Marshal(r.Langs)
	sparkB, _ := json.Marshal(r.Sparkline)
	latest := string(r.Latest)
	if latest == "" {
		latest = "{}"
	}
	if r.UpdatedAt == 0 {
		r.UpdatedAt = time.Now().Unix()
	}
	if r.ScanStatus == "" {
		r.ScanStatus = "idle"
	}
	_, err := s.db.Exec(`
INSERT INTO repos (id, name, path, default_branch, langs_json, head_sha, commit_count, latest_json, sparkline_json, updated_at, scan_status, scan_error, brand_title, icon_path, repo_url)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name=excluded.name,
	path=excluded.path,
	default_branch=excluded.default_branch,
	langs_json=excluded.langs_json,
	head_sha=excluded.head_sha,
	commit_count=excluded.commit_count,
	latest_json=excluded.latest_json,
	sparkline_json=excluded.sparkline_json,
	updated_at=excluded.updated_at,
	scan_status=excluded.scan_status,
	scan_error=excluded.scan_error,
	brand_title=CASE WHEN excluded.brand_title!='' THEN excluded.brand_title ELSE repos.brand_title END,
	icon_path=CASE WHEN excluded.icon_path!='' THEN excluded.icon_path ELSE repos.icon_path END,
	repo_url=CASE WHEN excluded.repo_url!='' THEN excluded.repo_url ELSE repos.repo_url END`,
		r.ID, r.Name, r.Path, r.DefaultBranch, string(langsB), r.HeadSHA, r.CommitCount, latest, string(sparkB), r.UpdatedAt, r.ScanStatus, r.ScanError, r.BrandTitle, r.IconPath, r.RepoURL)
	return err
}

func (s *Store) SetRepoScanStatus(repoID, status, errMsg string) error {
	_, err := s.db.Exec(`UPDATE repos SET scan_status=?, scan_error=?, updated_at=? WHERE id=?`,
		status, errMsg, time.Now().Unix(), repoID)
	return err
}

func (s *Store) ListRepos() ([]RepoRecord, error) {
	rows, err := s.db.Query(`SELECT id, name, path, default_branch, langs_json, head_sha, commit_count, latest_json, sparkline_json, updated_at, scan_status, scan_error, brand_title, icon_path, repo_url FROM repos ORDER BY updated_at DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RepoRecord
	for rows.Next() {
		var r RepoRecord
		var langsStr, latestStr, sparkStr string
		if err := rows.Scan(&r.ID, &r.Name, &r.Path, &r.DefaultBranch, &langsStr, &r.HeadSHA, &r.CommitCount, &latestStr, &sparkStr, &r.UpdatedAt, &r.ScanStatus, &r.ScanError, &r.BrandTitle, &r.IconPath, &r.RepoURL); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(langsStr), &r.Langs)
		_ = json.Unmarshal([]byte(sparkStr), &r.Sparkline)
		r.Latest = json.RawMessage(latestStr)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetRepo(id string) (*RepoRecord, error) {
	var r RepoRecord
	var langsStr, latestStr, sparkStr string
	err := s.db.QueryRow(`SELECT id, name, path, default_branch, langs_json, head_sha, commit_count, latest_json, sparkline_json, updated_at, scan_status, scan_error, brand_title, icon_path, repo_url FROM repos WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.Path, &r.DefaultBranch, &langsStr, &r.HeadSHA, &r.CommitCount, &latestStr, &sparkStr, &r.UpdatedAt, &r.ScanStatus, &r.ScanError, &r.BrandTitle, &r.IconPath, &r.RepoURL)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(langsStr), &r.Langs)
	_ = json.Unmarshal([]byte(sparkStr), &r.Sparkline)
	r.Latest = json.RawMessage(latestStr)
	return &r, nil
}

func (s *Store) GetRepoByPath(repoPath string) (*RepoRecord, error) {
	var id string
	err := s.db.QueryRow(`SELECT id FROM repos WHERE path=?`, repoPath).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetRepo(id)
}

func (s *Store) DeleteRepo(id string) error {
	_, err := s.db.Exec(`DELETE FROM repos WHERE id=?`, id)
	return err
}

// BlobCacheKey identifies a cached FileIR entry.
type BlobCacheKey struct {
	BlobSHA string
	RelPath string
}

func (s *Store) GetCachedBlobIRs(keys []BlobCacheKey) (map[BlobCacheKey]*lang.FileIR, error) {
	out := make(map[BlobCacheKey]*lang.FileIR, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	want := make(map[BlobCacheKey]struct{}, len(keys))
	shaSet := make(map[string]struct{}, len(keys))
	shas := make([]string, 0, len(keys))
	for _, k := range keys {
		want[k] = struct{}{}
		if _, ok := shaSet[k.BlobSHA]; !ok {
			shaSet[k.BlobSHA] = struct{}{}
			shas = append(shas, k.BlobSHA)
		}
	}

	const batchSize = 400
	for start := 0; start < len(shas); start += batchSize {
		end := start + batchSize
		if end > len(shas) {
			end = len(shas)
		}
		chunk := shas[start:end]
		placeholders := make([]byte, 0, len(chunk)*2)
		args := make([]any, 0, len(chunk)+1)
		args = append(args, lang.AnalyzerVersion)
		for i, sha := range chunk {
			if i > 0 {
				placeholders = append(placeholders, ',')
			}
			placeholders = append(placeholders, '?')
			args = append(args, sha)
		}
		q := "SELECT blob_sha, rel_path, ir_json FROM blob_ir WHERE analyzer_ver=? AND blob_sha IN (" + string(placeholders) + ")"
		// catscoop:allow chunked IN-clause batch lookup (400 SHAs per query)
		rows, err := s.db.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var sha, rel string
			var raw []byte
			if err := rows.Scan(&sha, &rel, &raw); err != nil {
				continue
			}
			k := BlobCacheKey{BlobSHA: sha, RelPath: rel}
			if _, needed := want[k]; !needed {
				continue
			}
			var ir lang.FileIR
			if json.Unmarshal(raw, &ir) == nil {
				out[k] = &ir
			}
		}
		_ = rows.Close()
	}
	return out, nil
}

func (s *Store) PutCachedBlobIRs(items map[BlobCacheKey]*lang.FileIR) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO blob_ir (analyzer_ver, blob_sha, rel_path, ir_json) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, ir := range items {
		b, err := json.Marshal(ir)
		if err != nil {
			continue
		}
		if _, err := stmt.Exec(lang.AnalyzerVersion, k.BlobSHA, k.RelPath, b); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SaveScanResult(repo RepoRecord, commits []CommitRow, snap RepoSnapshot, inners map[string]graph.InnerTopology) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	langsB, _ := json.Marshal(repo.Langs)
	sparkB, _ := json.Marshal(repo.Sparkline)
	latest := string(repo.Latest)
	if latest == "" {
		latest = "{}"
	}
	if _, err := tx.Exec(`
INSERT INTO repos (id, name, path, default_branch, langs_json, head_sha, commit_count, latest_json, sparkline_json, updated_at, scan_status, scan_error, brand_title, icon_path, repo_url)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name=excluded.name,
	path=excluded.path,
	default_branch=excluded.default_branch,
	langs_json=excluded.langs_json,
	head_sha=excluded.head_sha,
	commit_count=excluded.commit_count,
	latest_json=excluded.latest_json,
	sparkline_json=excluded.sparkline_json,
	updated_at=excluded.updated_at,
	scan_status=excluded.scan_status,
	scan_error=excluded.scan_error,
	brand_title=excluded.brand_title,
	icon_path=excluded.icon_path,
	repo_url=excluded.repo_url`,
		repo.ID, repo.Name, repo.Path, repo.DefaultBranch, string(langsB), repo.HeadSHA, repo.CommitCount, latest, string(sparkB), repo.UpdatedAt, repo.ScanStatus, repo.ScanError, repo.BrandTitle, repo.IconPath, repo.RepoURL); err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM commits WHERE repo_id=?`, repo.ID); err != nil {
		return err
	}
	cStmt, err := tx.Prepare(`INSERT INTO commits (repo_id, seq, sha, ts, author_id, author_name, author_email, subject, add_lines, del_lines, biz_net, files_changed, is_fix, metrics_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer cStmt.Close()
	for _, c := range commits {
		mb, _ := json.Marshal(c.Metrics)
		isFix := 0
		if c.IsFix {
			isFix = 1
		}
		if _, err := cStmt.Exec(repo.ID, c.Seq, c.SHA, c.TS, c.AuthorID, c.AuthorName, c.AuthorEmail, c.Subject, c.AddLines, c.DelLines, c.BizNet, c.FilesChanged, isFix, string(mb)); err != nil {
			return err
		}
	}

	subB := []byte(snap.Subsystems)
	if len(subB) == 0 {
		subB = []byte("[]")
	}
	evoB := []byte(snap.Evo)
	if len(evoB) == 0 {
		evoB = []byte("{}")
	}
	if _, err := tx.Exec(`
INSERT OR REPLACE INTO repo_snapshots (repo_id, head_sha, outer_topology_json, hotspots_json, findings_json, monoliths_json, duplicates_json, authors_json, subsystems_json, evo_json, summary_json, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		snap.RepoID, snap.HeadSHA, []byte(snap.OuterTopology), []byte(snap.Hotspots), []byte(snap.Findings),
		[]byte(snap.Monoliths), []byte(snap.Duplicates), []byte(snap.Authors), subB, evoB, []byte(snap.Summary), snap.UpdatedAt); err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM repo_inner_topology WHERE repo_id=?`, repo.ID); err != nil {
		return err
	}
	inStmt, err := tx.Prepare(`INSERT INTO repo_inner_topology (repo_id, module_id, inner_json) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer inStmt.Close()
	for modID, it := range inners {
		b, err := json.Marshal(it)
		if err != nil {
			continue
		}
		if _, err := inStmt.Exec(repo.ID, modID, b); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) GetCommits(repoID string, limit int) ([]CommitRow, error) {
	var rows *sql.Rows
	var err error
	if limit > 0 {
		rows, err = s.db.Query(`
SELECT seq, sha, ts, author_id, author_name, author_email, subject, add_lines, del_lines, biz_net, files_changed, is_fix, metrics_json
FROM (SELECT * FROM commits WHERE repo_id=? ORDER BY seq DESC LIMIT ?)
ORDER BY seq ASC`, repoID, limit)
	} else {
		rows, err = s.db.Query(`
SELECT seq, sha, ts, author_id, author_name, author_email, subject, add_lines, del_lines, biz_net, files_changed, is_fix, metrics_json
FROM commits WHERE repo_id=? ORDER BY seq ASC`, repoID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CommitRow
	for rows.Next() {
		var c CommitRow
		var isFix int
		var mStr string
		if err := rows.Scan(&c.Seq, &c.SHA, &c.TS, &c.AuthorID, &c.AuthorName, &c.AuthorEmail, &c.Subject, &c.AddLines, &c.DelLines, &c.BizNet, &c.FilesChanged, &isFix, &mStr); err != nil {
			return nil, err
		}
		c.IsFix = isFix != 0
		if len(c.SHA) >= 7 {
			c.ShortSHA = c.SHA[:7]
		} else {
			c.ShortSHA = c.SHA
		}
		_ = json.Unmarshal([]byte(mStr), &c.Metrics)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ScanKey reads only the analysis fingerprint; missing/legacy snapshots require replay.
func (s *Store) ScanKey(repoID string) string {
	var key string
	_ = s.db.QueryRow("SELECT json_extract(summary_json, '$.scanKey') FROM repo_snapshots WHERE repo_id=?", repoID).Scan(&key)
	return key
}

func (s *Store) GetSnapshot(repoID string) (*RepoSnapshot, error) {
	var snap RepoSnapshot
	var outer, hot, find, mono, dup, auth, subs, evo, sum []byte
	err := s.db.QueryRow(`SELECT repo_id, head_sha, outer_topology_json, hotspots_json, findings_json, monoliths_json, duplicates_json, authors_json, subsystems_json, evo_json, summary_json, updated_at FROM repo_snapshots WHERE repo_id=?`, repoID).
		Scan(&snap.RepoID, &snap.HeadSHA, &outer, &hot, &find, &mono, &dup, &auth, &subs, &evo, &sum, &snap.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	snap.OuterTopology = json.RawMessage(outer)
	snap.Hotspots = json.RawMessage(hot)
	snap.Findings = json.RawMessage(find)
	snap.Monoliths = json.RawMessage(mono)
	snap.Duplicates = json.RawMessage(dup)
	snap.Authors = json.RawMessage(auth)
	snap.Subsystems = json.RawMessage(subs)
	snap.Evo = json.RawMessage(evo)
	snap.Summary = json.RawMessage(sum)
	return &snap, nil
}

func (s *Store) UpsertBenchRecords(repoID string, recs []BenchRecord) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO bench_runs (repo_id, sha, ts, record_json) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range recs {
		sha := r.FullSHA
		if sha == "" {
			sha = r.SHA
		}
		if sha == "" {
			continue
		}
		b, err := json.Marshal(r)
		if err != nil {
			continue
		}
		if _, err := stmt.Exec(repoID, sha, r.TS, b); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListBenchRecords(repoID string) ([]BenchRecord, error) {
	rows, err := s.db.Query(`SELECT record_json FROM bench_runs WHERE repo_id=? ORDER BY ts ASC, sha ASC`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BenchRecord
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r BenchRecord
		if json.Unmarshal(raw, &r) == nil {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

func (s *Store) UpsertCIRecords(repoID string, recs []CIRecord) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO ci_runs (repo_id, sha, run_id, conclusion, duration_sec, test_passed, test_skipped, details_json, ts) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range recs {
		if r.SHA == "" {
			continue
		}
		det := []byte(r.Details)
		if len(det) == 0 {
			det = []byte("{}")
		}
		if _, err := stmt.Exec(repoID, r.SHA, r.RunID, r.Conclusion, r.DurationSec, r.TestPassed, r.TestSkipped, det, r.TS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListCIRecords(repoID string) (map[string]CIRecord, error) {
	rows, err := s.db.Query(`SELECT sha, run_id, conclusion, duration_sec, test_passed, test_skipped, details_json, ts FROM ci_runs WHERE repo_id=?`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]CIRecord{}
	for rows.Next() {
		var r CIRecord
		var det []byte
		if err := rows.Scan(&r.SHA, &r.RunID, &r.Conclusion, &r.DurationSec, &r.TestPassed, &r.TestSkipped, &det, &r.TS); err != nil {
			return nil, err
		}
		r.Details = json.RawMessage(det)
		out[r.SHA] = r
		if len(r.SHA) >= 7 {
			out[r.SHA[:7]] = r
		}
	}
	return out, rows.Err()
}

func (s *Store) GetInnerTopology(repoID, moduleID string) (json.RawMessage, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT inner_json FROM repo_inner_topology WHERE repo_id=? AND module_id=?`, repoID, moduleID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}
