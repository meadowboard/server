package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Contact is a person outside the workspace who sent a request
// (specs/requests.md, Contacts).
type Contact struct {
	ActorID     string
	DisplayName string
	Email       string // lower case
	Locale      string
}

// Request is what someone outside the workspace sent through an intake
// (specs/requests.md).
type Request struct {
	ID              string
	Number          int64
	IntakeID        string
	IntakeKind      string
	ProjectID       string
	Subject         string
	Contact         Contact
	Channel         string
	State           string
	AssigneeActorID string   // empty when unassigned
	ItemIDs         []string // linked items the viewer may see, sorted
	ReceivedAt      time.Time
	LastMessageAt   time.Time
	ClosedAt        *time.Time
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int64
}

// RequestMessage is a message in a request's conversation with its
// contact.
type RequestMessage struct {
	ID            string
	RequestID     string
	Direction     string // in or out
	AuthorActorID string
	ActorID       string
	OnBehalfOfID  string
	BodyMD        string
	CreatedAt     time.Time
}

// RequestNote is an internal note on a request.
type RequestNote struct {
	ID            string
	RequestID     string
	AuthorActorID string
	OnBehalfOfID  string
	BodyMD        string
	CreatedAt     time.Time
}

// RequestFilter narrows ListRequests. Empty fields don't filter;
// Unassigned asks for requests without an assignee.
type RequestFilter struct {
	State           string
	IntakeID        string
	ItemID          string
	AssigneeActorID string
	Unassigned      bool
}

// RequestCursor is where a page of ListRequests continues.
type RequestCursor struct {
	ReceivedAt time.Time
	ID         string
}

// readsRequests reports whether the viewer may read requests at all: a
// signed-in member who isn't a guest, or an app, with requests:read.
func readsRequests(v Viewer) bool {
	return v.ActorID != "" && v.Role != "guest" && v.Role != "public" && v.has("requests:read")
}

// request returns a predicate that is true when the viewer may see the
// request r of intake n in project p (specs/requests.md, Who sees what).
func (q *visibility) request(n, p string) string {
	if !readsRequests(q.v) {
		return "false"
	}
	isApp := `EXISTS (SELECT 1 FROM actors x WHERE x.id = ` + q.arg(q.v.ActorID) + `::uuid AND x.kind = 'app')`
	// Every placeholder taken must be used, so the branches build only
	// what they use.
	who := []string{"true"}
	if !q.admin() {
		who = []string{
			`EXISTS (SELECT 1 FROM intake_handlers h WHERE h.intake_id = ` + n + `.id AND h.actor_id IN ` + q.actors() + `)`,
			`(` + n + `.kind = 'support' AND NOT EXISTS (SELECT 1 FROM intake_handlers h WHERE h.intake_id = ` + n + `.id))`,
			`(` + n + `.kind = 'support' AND ` + isApp + `)`,
		}
	}
	return `(` + q.project(p) + ` AND (` + strings.Join(who, " OR ") + `) AND NOT (` + n + `.kind = 'security' AND ` + isApp + `))`
}

// requestOf returns a predicate that is true when the viewer may see the
// request with the given id.
func (q *visibility) requestOf(id string) string {
	if !readsRequests(q.v) {
		return "false"
	}
	return `EXISTS (SELECT 1 FROM requests r JOIN intakes n ON n.id = r.intake_id JOIN projects p ON p.id = n.project_id
		WHERE r.id = ` + id + ` AND ` + q.request("n", "p") + `)`
}

const requestColumns = `r.id::text, r.number, r.intake_id::text, n.kind, n.project_id::text, r.subject,
	c.actor_id::text, a.display_name, c.email, c.locale, r.channel, r.state, coalesce(r.assignee_actor_id::text, ''),
	r.received_at, r.last_message_at, r.closed_at, r.created_by::text, r.created_at, r.updated_at, r.version`

const requestFrom = ` FROM requests r JOIN intakes n ON n.id = r.intake_id JOIN projects p ON p.id = n.project_id
	JOIN contacts c ON c.actor_id = r.contact_actor_id JOIN actors a ON a.id = c.actor_id`

func scanRequest(row pgx.Row) (Request, error) {
	var r Request
	err := row.Scan(&r.ID, &r.Number, &r.IntakeID, &r.IntakeKind, &r.ProjectID, &r.Subject,
		&r.Contact.ActorID, &r.Contact.DisplayName, &r.Contact.Email, &r.Contact.Locale, &r.Channel, &r.State, &r.AssigneeActorID,
		&r.ReceivedAt, &r.LastMessageAt, &r.ClosedAt, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt, &r.Version)
	return r, err
}

// ListRequests returns up to limit requests the viewer may see that match
// f, newest first by received_at and then id.
func (db *DB) ListRequests(ctx context.Context, v Viewer, f RequestFilter, after *RequestCursor, limit int) ([]Request, error) {
	if !readsRequests(v) {
		return []Request{}, nil
	}
	q := newVisibility(v)
	where := []string{q.request("n", "p")}
	if f.State != "" {
		where = append(where, "r.state = "+q.arg(f.State))
	}
	if f.IntakeID != "" {
		where = append(where, "r.intake_id = "+q.arg(f.IntakeID)+"::uuid")
	}
	if f.ItemID != "" {
		where = append(where, "EXISTS (SELECT 1 FROM request_items ri WHERE ri.request_id = r.id AND ri.item_id = "+q.arg(f.ItemID)+"::uuid)")
	}
	if f.Unassigned {
		where = append(where, "r.assignee_actor_id IS NULL")
	} else if f.AssigneeActorID != "" {
		where = append(where, "r.assignee_actor_id = "+q.arg(f.AssigneeActorID)+"::uuid")
	}
	if after != nil {
		where = append(where, "(r.received_at, r.id) < ("+q.arg(after.ReceivedAt)+", "+q.arg(after.ID)+"::uuid)")
	}
	rows, err := db.pool.Query(ctx, `SELECT `+requestColumns+requestFrom+` WHERE `+strings.Join(where, " AND ")+`
		ORDER BY r.received_at DESC, r.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: list requests: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Request, error) { return scanRequest(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list requests: %w", err)
	}
	return out, db.addRequestItems(ctx, v, out)
}

// GetRequest returns a request the viewer may see with its messages and
// notes, oldest first, or ErrNotFound.
func (db *DB) GetRequest(ctx context.Context, v Viewer, id string) (Request, []RequestMessage, []RequestNote, error) {
	if !readsRequests(v) {
		return Request{}, nil, nil, ErrNotFound
	}
	q := newVisibility(v, id)
	r, err := scanRequest(db.pool.QueryRow(ctx, `SELECT `+requestColumns+requestFrom+` WHERE r.id = $1 AND `+q.request("n", "p"), q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, nil, nil, ErrNotFound
	}
	if err != nil {
		return Request{}, nil, nil, fmt.Errorf("store: get request: %w", err)
	}
	list := []Request{r}
	if err := db.addRequestItems(ctx, v, list); err != nil {
		return Request{}, nil, nil, err
	}
	r = list[0]
	rows, err := db.pool.Query(ctx, `SELECT id::text, request_id::text, direction, author_actor_id::text, actor_id::text,
		on_behalf_of_actor_id::text, body_md, created_at FROM request_messages WHERE request_id = $1 ORDER BY created_at, id`, id)
	if err != nil {
		return Request{}, nil, nil, fmt.Errorf("store: get request: %w", err)
	}
	msgs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (RequestMessage, error) {
		var m RequestMessage
		return m, row.Scan(&m.ID, &m.RequestID, &m.Direction, &m.AuthorActorID, &m.ActorID, &m.OnBehalfOfID, &m.BodyMD, &m.CreatedAt)
	})
	if err != nil {
		return Request{}, nil, nil, fmt.Errorf("store: get request: %w", err)
	}
	rows, err = db.pool.Query(ctx, `SELECT id::text, request_id::text, author_actor_id::text, on_behalf_of_actor_id::text, body_md, created_at
		FROM request_notes WHERE request_id = $1 ORDER BY created_at, id`, id)
	if err != nil {
		return Request{}, nil, nil, fmt.Errorf("store: get request: %w", err)
	}
	notes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (RequestNote, error) {
		var n RequestNote
		return n, row.Scan(&n.ID, &n.RequestID, &n.AuthorActorID, &n.OnBehalfOfID, &n.BodyMD, &n.CreatedAt)
	})
	if err != nil {
		return Request{}, nil, nil, fmt.Errorf("store: get request: %w", err)
	}
	return r, msgs, notes, nil
}

// LockRequest returns a request the viewer may see and locks it until the
// transaction ends, or ErrNotFound.
func (tx *Tx) LockRequest(ctx context.Context, v Viewer, id string) (Request, error) {
	if !readsRequests(v) {
		return Request{}, ErrNotFound
	}
	q := newVisibility(v, id)
	r, err := scanRequest(tx.tx.QueryRow(ctx, `SELECT `+requestColumns+requestFrom+` WHERE r.id = $1 AND `+q.request("n", "p")+` FOR UPDATE OF r`, q.args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("store: lock request: %w", err)
	}
	return r, nil
}

// ContactForEmail returns the contact with the address, creating it with
// the given id, name and locale when there is none. The address is
// compared in lower case.
func (tx *Tx) ContactForEmail(ctx context.Context, c Contact, at time.Time) (Contact, error) {
	c.Email = strings.ToLower(c.Email)
	// Serialise creation for the same address, so two submissions at once
	// get the same contact.
	if _, err := tx.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('contact:' || $1, 0))`, c.Email); err != nil {
		return Contact{}, fmt.Errorf("store: contact: %w", err)
	}
	var got Contact
	err := tx.tx.QueryRow(ctx, `SELECT c.actor_id::text, a.display_name, c.email, c.locale FROM contacts c
		JOIN actors a ON a.id = c.actor_id WHERE c.email = $1`, c.Email).Scan(&got.ActorID, &got.DisplayName, &got.Email, &got.Locale)
	if err == nil {
		return got, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Contact{}, fmt.Errorf("store: contact: %w", err)
	}
	if err := tx.InsertActor(ctx, Actor{ID: c.ActorID, Kind: "contact", DisplayName: c.DisplayName, Status: "active"}, at); err != nil {
		return Contact{}, err
	}
	if _, err := tx.tx.Exec(ctx, `INSERT INTO contacts (actor_id, email, locale, created_at) VALUES ($1, $2, $3, $4)`,
		c.ActorID, c.Email, c.Locale, at); err != nil {
		return Contact{}, fmt.Errorf("store: contact: %w", err)
	}
	return c, nil
}

// NextRequestNumber takes the workspace's next request number.
func (tx *Tx) NextRequestNumber(ctx context.Context) (int64, error) {
	var n int64
	if err := tx.tx.QueryRow(ctx, `UPDATE request_numbers SET next = next + 1 RETURNING next - 1`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: request number: %w", err)
	}
	return n, nil
}

// InsertRequest stores a new request.
func (tx *Tx) InsertRequest(ctx context.Context, r Request) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO requests (id, number, intake_id, subject, contact_actor_id, channel, state, assignee_actor_id,
		received_at, last_message_at, closed_at, created_by, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
		r.ID, r.Number, r.IntakeID, r.Subject, r.Contact.ActorID, r.Channel, r.State, nullIfEmpty(r.AssigneeActorID),
		r.ReceivedAt, r.LastMessageAt, r.ClosedAt, r.CreatedBy, r.CreatedAt, r.UpdatedAt, max(r.Version, 1))
	if err != nil {
		return fmt.Errorf("store: insert request: %w", err)
	}
	return nil
}

// InsertRequestMessage stores a message and moves its request's
// last_message_at.
func (tx *Tx) InsertRequestMessage(ctx context.Context, m RequestMessage) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO request_messages (id, request_id, direction, author_actor_id, actor_id, on_behalf_of_actor_id, body_md, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, m.ID, m.RequestID, m.Direction, m.AuthorActorID, m.ActorID, m.OnBehalfOfID, m.BodyMD, m.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert request message: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE requests SET last_message_at = greatest(last_message_at, $2) WHERE id = $1`, m.RequestID, m.CreatedAt); err != nil {
		return fmt.Errorf("store: insert request message: %w", err)
	}
	return nil
}

// UpdateRequestState stores a request's state and closed_at, and returns
// its new version.
func (tx *Tx) UpdateRequestState(ctx context.Context, id, state string, closedAt *time.Time, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE requests SET state = $2, closed_at = $3, updated_at = $4, version = version + 1
		WHERE id = $1 RETURNING version`, id, state, closedAt, at).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: update request: %w", err)
	}
	return version, nil
}

// IntakeHasRequests reports whether any request came through the intake.
func (tx *Tx) IntakeHasRequests(ctx context.Context, id string) (bool, error) {
	var has bool
	if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM requests WHERE intake_id = $1)`, id).Scan(&has); err != nil {
		return false, fmt.Errorf("store: intake requests: %w", err)
	}
	return has, nil
}

// InsertRequestNote stores an internal note.
func (tx *Tx) InsertRequestNote(ctx context.Context, n RequestNote) error {
	_, err := tx.tx.Exec(ctx, `INSERT INTO request_notes (id, request_id, author_actor_id, on_behalf_of_actor_id, body_md, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, n.ID, n.RequestID, n.AuthorActorID, n.OnBehalfOfID, n.BodyMD, n.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert request note: %w", err)
	}
	return nil
}

// UpdateRequestAssignee stores who a request is assigned to (empty for
// nobody) and returns its new version.
func (tx *Tx) UpdateRequestAssignee(ctx context.Context, id, assignee string, at time.Time) (int64, error) {
	var version int64
	err := tx.tx.QueryRow(ctx, `UPDATE requests SET assignee_actor_id = $2, updated_at = $3, version = version + 1
		WHERE id = $1 RETURNING version`, id, nullIfEmpty(assignee), at).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: update request: %w", err)
	}
	return version, nil
}

// addRequestItems fills in the items each request links to that the
// viewer may see.
func (db *DB) addRequestItems(ctx context.Context, v Viewer, rs []Request) error {
	ids := make([]string, len(rs))
	at := map[string]int{}
	for i, r := range rs {
		ids[i], at[r.ID] = r.ID, i
		rs[i].ItemIDs = []string{}
	}
	if len(ids) == 0 {
		return nil
	}
	q := newVisibility(v, ids)
	rows, err := db.pool.Query(ctx, `SELECT ri.request_id::text, ri.item_id::text FROM request_items ri
		JOIN items i ON i.id = ri.item_id JOIN projects p ON p.id = i.project_id
		WHERE ri.request_id = ANY($1::uuid[]) AND `+q.item("i", "p")+` ORDER BY ri.item_id::text`, q.args...)
	if err != nil {
		return fmt.Errorf("store: request items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var request, item string
		if err := rows.Scan(&request, &item); err != nil {
			return fmt.Errorf("store: request items: %w", err)
		}
		rs[at[request]].ItemIDs = append(rs[at[request]].ItemIDs, item)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("store: request items: %w", err)
	}
	return nil
}

// LinkRequestItem links a request to an item and reports whether the
// link is new.
func (tx *Tx) LinkRequestItem(ctx context.Context, requestID, itemID, by string, at time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO request_items (request_id, item_id, linked_by, created_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, requestID, itemID, by, at)
	if err != nil {
		return false, fmt.Errorf("store: link request item: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// UnlinkRequestItem removes a link and reports whether there was one.
func (tx *Tx) UnlinkRequestItem(ctx context.Context, requestID, itemID string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM request_items WHERE request_id = $1 AND item_id = $2`, requestID, itemID)
	if err != nil {
		return false, fmt.Errorf("store: unlink request item: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// CountRequestItems counts the items a request links to, visible or not.
func (tx *Tx) CountRequestItems(ctx context.Context, requestID string) (int, error) {
	var n int
	if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM request_items WHERE request_id = $1`, requestID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count request items: %w", err)
	}
	return n, nil
}

// RequestItemLinked reports whether a request links to an item.
func (tx *Tx) RequestItemLinked(ctx context.Context, requestID, itemID string) (bool, error) {
	var linked bool
	if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM request_items WHERE request_id = $1 AND item_id = $2)`, requestID, itemID).Scan(&linked); err != nil {
		return false, fmt.Errorf("store: request item: %w", err)
	}
	return linked, nil
}
