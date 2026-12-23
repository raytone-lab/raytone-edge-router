package main

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/raytone-lab/raytone-edge-router/internal/agentapi"
	"github.com/raytone-lab/raytone-edge-router/internal/gateway"
	_ "modernc.org/sqlite"
)

const defaultDailyTokens = 100_000_000

type object = map[string]any
type policy struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Revision int      `json:"revision"`
	WiFi     bool     `json:"wifi"`
	Models   []string `json:"models"`
	Limit    int      `json:"limit"`
}
type owner struct {
	policy
	Version           int `json:"version"` // Internal session fence. Never sent to the console.
	KeyID             string
	Sealed            []byte `json:"sealed,omitempty"`
	Digest            agentapi.Digest
	PMK               [2]string
	GatewayID, Secret string
}
type modelList []string

// Accept a single saved model as well as a selection of models.
func (m *modelList) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var id string
		if err := json.Unmarshal(data, &id); err != nil {
			return err
		}
		*m = modelList{id}
		return nil
	}
	return json.Unmarshal(data, (*[]string)(m))
}

type state struct {
	Owners       []owner
	Providers    map[string]modelList
	ProviderKeys map[string][]byte `json:"providerKeys,omitempty"`
	Custom       map[string]gateway.Spec
	Salt         []byte
}
type command struct {
	Action string `json:"action"`
	Pass   string `json:"pass,omitempty"`
	policy
	Session  string         `json:"session"`
	Device   string         `json:"device"`
	Day      string         `json:"day"`
	Provider providerChange `json:"provider"`
	Before   int64          `json:"before"`
}

// Apply a default only when the caller omitted the limit. Explicit zero is
// still invalid for an account with model access.
func (c *command) UnmarshalJSON(raw []byte) error {
	type plain command
	var v plain
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	if v.Action == "create" && len(v.Models) > 0 && v.Limit == 0 {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		for key := range fields {
			if strings.EqualFold(key, "limit") {
				return errors.New("invalid")
			}
		}
		v.Limit = defaultDailyTokens
	}
	*c = command(v)
	return nil
}

type service struct {
	reserveMu     sync.Mutex
	pending       []*reservation
	previews      []modelPreview
	welcomes      map[string]welcome
	welcomeEvents []welcomeEvent
	nextWindows   *windowsTrial
	notify        func(string, bool) bool
	mu            sync.Mutex
	state
	db                    *sql.DB
	keyPath               string
	admin                 string
	aps                   [2]*monitor
	resumes               map[string]resume
	synced                map[string]bool
	gatewayOK, wirelessOK bool
	providerEnabled       map[string]bool
	switchesRead          time.Time
	proofs                playgroundProofs
}

func token(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }
func openService(path string) (*service, error) {
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS config(id INTEGER PRIMARY KEY, data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS calls(id TEXT PRIMARY KEY,account TEXT,version INT,device TEXT,session TEXT,model TEXT,kid TEXT,at INT,day TEXT,reserved INT,used INT DEFAULT 0,status TEXT,code INT DEFAULT 0);
 CREATE INDEX IF NOT EXISTS byowner ON calls(account,day);
 CREATE TABLE IF NOT EXISTS call_clients(call_id TEXT PRIMARY KEY,client TEXT NOT NULL,client_version TEXT NOT NULL,endpoint TEXT NOT NULL) WITHOUT ROWID;
 CREATE TRIGGER IF NOT EXISTS calls_delete_client AFTER DELETE ON calls BEGIN DELETE FROM call_clients WHERE call_id=OLD.id; END;
 CREATE TABLE IF NOT EXISTS records(id TEXT PRIMARY KEY,seq INT,req TEXT,tokens INT);
 CREATE INDEX IF NOT EXISTS byrequest ON records(req);
 CREATE TABLE IF NOT EXISTS checkpoint(id INTEGER PRIMARY KEY,cursor TEXT);
 INSERT OR IGNORE INTO checkpoint VALUES(1,'start');
 CREATE TABLE IF NOT EXISTS sessions(id TEXT PRIMARY KEY,account TEXT,version INT,device TEXT,band TEXT,started INT,ended INT);
 `)
	if e != nil {
		db.Close()
		return nil, e
	}
	b := &service{db: db, keyPath: path + ".key", synced: map[string]bool{}}
	b.resumes = b.takeHandoff(path + ".handoff")
	if _, err := db.Exec("UPDATE sessions SET ended=unixepoch() WHERE ended IS NULL"); err != nil {
		db.Close()
		return nil, err
	}
	var data []byte
	e = db.QueryRow("SELECT data FROM config WHERE id=1").Scan(&data)
	if errors.Is(e, sql.ErrNoRows) {
		b.Salt = make([]byte, 32)
		rand.Read(b.Salt)
		b.Providers = map[string]modelList{}
		e = b.save(b.state)
	} else if e == nil {
		e = json.Unmarshal(data, &b.state)
	}
	if e != nil {
		db.Close()
		return nil, e
	}
	return b, nil
}
func (b *service) save(s state) error {
	raw, e := json.Marshal(s)
	if e != nil {
		return e
	}
	_, e = b.db.Exec("INSERT OR REPLACE INTO config VALUES(1,?)", raw)
	if e == nil {
		b.state = s
	}
	return e
}
func (b *service) account(id string) *owner {
	for i := range b.Owners {
		if b.Owners[i].ID == id {
			return &b.Owners[i]
		}
	}
	return nil
}
func (b *service) update(c command) (string, error) {
	invalid := errors.New("invalid")
	existing := b.account(c.ID)
	var a owner
	if c.Action == "create" {
		if existing != nil || c.ID != "" || len(b.Owners) >= 128 {
			return "", invalid
		}
		a.ID = "W-" + strings.ToUpper(token(4))
	} else {
		if existing == nil || c.Revision != existing.Revision {
			return "", errors.New("conflict")
		}
		a = *existing
	}
	if c.Action != "rotate" {
		c.Name = strings.TrimSpace(c.Name)
		if c.Name == "" || len([]rune(c.Name)) > 40 || strings.IndexFunc(c.Name, unicode.IsControl) >= 0 || len(c.Models) > len(b.models()) || c.Limit < 0 || c.Limit > 1000000000 || len(c.Models) > 0 && c.Limit == 0 {
			return "", invalid
		}
		for _, m := range b.Owners {
			if m.ID != a.ID && strings.EqualFold(m.Name, c.Name) {
				return "", errors.New("duplicate")
			}
		}
		slices.Sort(c.Models)
		for i, m := range c.Models {
			p, k, ok := strings.Cut(m, "/")
			if !ok || k == "" || !slices.Contains(b.Providers[p], k) || i > 0 && c.Models[i-1] == m {
				return "", invalid
			}
		}
		a.Name = c.Name
		a.Models = c.Models
		a.WiFi = c.WiFi
		a.Limit = c.Limit
	}
	var pass string
	if c.Action == "create" || c.Action == "rotate" {
		var e error
		pass, a.Digest, e = agentapi.NewWiFiPassword()
		if e != nil {
			return "", e
		}
		a.Version++
		a.KeyID = "rb" + token(6)
		if e = b.seal(&a, pass); e != nil {
			return "", e
		}
		for i, ssid := range ssids {
			key, e := pbkdf2.Key(sha1.New, pass, []byte(ssid), 4096, 32)
			if e != nil {
				return "", e
			}
			a.PMK[i] = hex.EncodeToString(key)
		}
	}
	a.Revision++
	s := b.state
	s.Owners = slices.Clone(b.Owners)
	if existing == nil {
		s.Owners = append(s.Owners, a)
	} else {
		for i := range s.Owners {
			if s.Owners[i].ID == a.ID {
				s.Owners[i] = a
			}
		}
	}
	if e := b.save(s); e != nil {
		return "", e
	}
	delete(b.synced, a.ID)
	return pass, nil
}
func day(t time.Time) string { return t.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02") }

type usage struct{ Requests, Used, Held int }

func (b *service) totals(id, date string) (usage, error) {
	var u usage
	err := b.db.QueryRow(`SELECT count(*),coalesce(sum(used),0),coalesce(sum(reserved),0) FROM calls WHERE account=? AND day=?`, id, date).Scan(&u.Requests, &u.Used, &u.Held)
	return u, err
}

// Reserve once under the same lock as policy changes. Incomplete responses
// stay outstanding until the gateway reports the corresponding request.
func (b *service) canReserve(a *owner, st agentapi.Station, route string) bool {
	if !strings.HasPrefix(route, "auto/") {
		return b.routeEnabled(route) && slices.Contains(a.Models, route)
	}
	// Recheck every group member against the policy held at reservation time.
	current := map[string]bool{}
	for _, m := range a.Models {
		if b.routeEnabled(m) {
			current[m] = true
		}
	}
	return maps.Equal(current, st.Models) && agentapi.Routes(current)[agentapi.PublicID(route)] == route
}

type reservation struct {
	ctx     context.Context
	station agentapi.Station
	model   string
	hold    int
	id      string
	status  int
	done    chan struct{}
}

func (b *service) reserve(ctx context.Context, st agentapi.Station, model string, body json.RawMessage) (string, int) {
	var req struct {
		Max        int `json:"max_tokens"`
		Completion int `json:"max_completion_tokens"`
		Messages   []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &req) != nil {
		return "", 503
	}
	for _, m := range req.Messages {
		if m.Content != nil {
			if _, ok := m.Content.(string); !ok {
				return "", 403
			}
		}
	}
	hold := len(body) + len(req.Messages)*32 + 256 + max(req.Max, req.Completion)

	r := &reservation{ctx: ctx, station: st, model: model, hold: hold, done: make(chan struct{})}
	b.reserveMu.Lock()
	b.pending = append(b.pending, r)
	leader := len(b.pending) == 1
	b.reserveMu.Unlock()
	if leader {
		time.Sleep(2 * time.Millisecond)
		b.flushReservations()
	}
	<-r.done
	return r.id, r.status
}

func (b *service) flushReservations() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reserveMu.Lock()
	batch := b.pending
	b.pending = nil
	b.reserveMu.Unlock()

	ok := b.reserveBatch(batch)
	for _, r := range batch {
		if !ok {
			r.id, r.status = "", 503
		}
		close(r.done)
	}
}

func (b *service) reserveBatch(batch []*reservation) bool {
	tx, err := b.db.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	now := time.Now()
	for _, r := range batch {
		if r.ctx.Err() != nil {
			r.status = 503
			continue
		}
		r.id, r.status = b.reserveOne(tx, r.station, r.model, r.hold, now)
		if r.status == 503 {
			return false
		}
	}
	return tx.Commit() == nil
}

func (b *service) reserveOne(tx *sql.Tx, st agentapi.Station, model string, hold int, now time.Time) (string, int) {
	a := b.account(st.Account)
	if a == nil || !a.WiFi || a.KeyID != st.CredentialVersion || !b.synced[a.ID] || !b.canReserve(a, st, model) || !b.wirelessOK || !b.gatewayOK {
		return "", 403
	}
	var live int
	if e := tx.QueryRow(`SELECT count(*) FROM sessions WHERE id=? AND account=? AND version=? AND device=? AND ended IS NULL`, st.Identity.Session, a.ID, a.Version, st.Device).Scan(&live); e != nil {
		return "", 503
	}
	if live != 1 || a.Secret == "" || a.Secret != st.GatewayKey {
		return "", 403
	}

	id := "rq" + token(14)
	res, e := tx.Exec(`INSERT INTO calls(id,account,version,device,session,model,kid,at,day,reserved,status)
 SELECT ?,?,?,?,?,?,?,?,?,?, 'pending' WHERE ?+(SELECT coalesce(sum(used+reserved),0) FROM calls WHERE account=? AND day=?)<=?`, id, a.ID, a.Version, st.Device, st.Identity.Session, model, a.GatewayID, now.Unix(), day(now), hold, hold, a.ID, day(now), a.Limit)
	if e != nil {
		return "", 503
	}
	n, e := res.RowsAffected()
	if e != nil {
		return "", 503
	}
	if n == 0 {
		return "", 429
	}
	client, version, endpoint := agentapi.CanonicalClientInfo(st.Client, st.ClientVersion, st.Endpoint)
	if _, e = tx.Exec(`INSERT INTO call_clients(call_id,client,client_version,endpoint) VALUES(?,?,?,?)`, id, client, version, endpoint); e != nil {
		return "", 503
	}
	return id, 0
}

// Gateway admission rejections can be absent from the usage feed. Only an
// explicit 429 can release this reservation here. A late usage record still
// settles normally, and an earlier settlement wins over this notification.
func (b *service) rateLimited(id string) {
	_, err := b.db.Exec(`UPDATE calls SET status='rejected',code=429,reserved=0
 WHERE id=? AND status='pending' AND code=0 AND used=0
 AND NOT EXISTS (SELECT 1 FROM records WHERE req=?)`, id, id)
	if err != nil {
		b.mu.Lock()
		b.gatewayOK = false
		b.mu.Unlock()
	}
}

func (b *service) audit(c command) (object, error) {
	rows, e := b.db.Query(`SELECT calls.rowid,calls.id,calls.account,calls.device,calls.session,calls.model,calls.at,calls.reserved,calls.used,calls.status,calls.code,coalesce(call_clients.client,''),coalesce(call_clients.client_version,''),coalesce(call_clients.endpoint,'')
 FROM calls LEFT JOIN call_clients ON call_clients.call_id=calls.id
 WHERE (?='' OR calls.account=?) AND (?='' OR calls.session=?) AND (?='' OR calls.day=?) AND (?=0 OR calls.rowid<?)
 ORDER BY calls.rowid DESC LIMIT 100`, c.ID, c.ID, c.Session, c.Session, c.Day, c.Day, c.Before, c.Before)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	calls := []object{}
	for rows.Next() {
		var row, at, held, used, code int
		var id, account, device, session, model, status, client, version, endpoint string
		if e = rows.Scan(&row, &id, &account, &device, &session, &model, &at, &held, &used, &status, &code, &client, &version, &endpoint); e != nil {
			return nil, e
		}
		client, version, endpoint = agentapi.CanonicalClientInfo(client, version, endpoint)
		calls = append(calls, object{"row": row, "id": id, "account": account, "device": device, "session": session, "model": model, "at": at, "held": held, "used": used, "status": status, "code": code, "client": client, "clientVersion": version, "endpoint": endpoint})
	}
	return object{"calls": calls}, rows.Err()
}

func (b *service) accountSynced(a *owner) bool {
	return b.synced[a.ID] && (len(a.Models) == 0 || b.gatewayOK)
}

func (b *service) removable(a *owner) error {
	if a.WiFi || !b.synced[a.ID] || !b.wirelessOK {
		return errors.New("invalid")
	}
	var history bool
	if e := b.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM calls WHERE account=?) OR EXISTS(SELECT 1 FROM sessions WHERE account=?)`, a.ID, a.ID).Scan(&history); e != nil {
		return e
	}
	if history {
		return errors.New("history")
	}
	if !b.accountSynced(a) {
		return errors.New("invalid")
	}
	return nil
}

func (b *service) remove(c command) error {
	a := b.account(c.ID)
	if a == nil || a.Revision != c.Revision {
		return errors.New("conflict")
	}
	if e := b.removable(a); e != nil {
		return e
	}
	s := b.state
	s.Owners = slices.DeleteFunc(slices.Clone(s.Owners), func(o owner) bool { return o.ID == c.ID })
	if err := b.save(s); err != nil {
		return err
	}
	delete(b.synced, c.ID)
	return nil
}
