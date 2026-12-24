package route

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MishraShardendu22/controller"
	"github.com/MishraShardendu22/database"
	"github.com/MishraShardendu22/middleware"
	"github.com/MishraShardendu22/models"
	"github.com/MishraShardendu22/util"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/kamva/mgm/v3"
)

const (
	testReviewKey = "review-key-for-tests"
	testJWTSecret = "jwt-secret-for-tests"
)

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// memoryStore mirrors MongoReviewStore. The same tests run against a real
// MongoDB when REVIEW_TEST_MONGODB_URI is set.
type memoryStore struct {
	posts map[string]models.ReviewPost
	media map[string]models.ReviewMediaFile
}

func (m *memoryStore) Posts(context.Context) ([]models.ReviewPost, error) {
	out := []models.ReviewPost{}
	for _, p := range m.posts {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date+out[i].ID < out[j].Date+out[j].ID })
	return out, nil
}

func (m *memoryStore) Decide(_ context.Context, id string, d models.ReviewDecision, seen *models.ReviewSeen) error {
	id = strings.Clone(id)
	p, ok := m.posts[id]
	if !ok {
		return database.ErrReviewNotFound
	}
	var at time.Time
	if p.Decision != nil {
		at = p.Decision.DecidedAt
	}
	if p.Revision != d.Revision || (seen != nil && !seen.At.Equal(at)) {
		return database.ErrReviewStale
	}
	p.Decision, p.History = &d, append(p.History, d)
	m.posts[id] = p
	return nil
}

func (m *memoryStore) Save(_ context.Context, posts []models.ReviewPost) error {
	for _, p := range posts {
		old := m.posts[p.ID]
		old.ID, old.ReviewContent = p.ID, p.ReviewContent
		m.posts[p.ID] = old
	}
	return nil
}

func (m *memoryStore) Remove(_ context.Context, ids []string) (n int64, _ error) {
	for _, id := range ids {
		if _, ok := m.posts[id]; ok {
			delete(m.posts, id)
			n++
		}
	}
	return n, nil
}

func (m *memoryStore) MissingMedia(_ context.Context, hashes []string) ([]string, error) {
	out := []string{}
	for _, h := range hashes {
		if _, ok := m.media[h]; !ok {
			out = append(out, h)
		}
	}
	return out, nil
}

func (m *memoryStore) PutMedia(_ context.Context, f models.ReviewMediaFile) error {
	f.Hash, f.Type, f.Data = strings.Clone(f.Hash), strings.Clone(f.Type), bytes.Clone(f.Data)
	m.media[f.Hash] = f
	return nil
}

func (m *memoryStore) GetMedia(_ context.Context, hash string) (*models.ReviewMediaFile, error) {
	f, ok := m.media[hash]
	if !ok {
		return nil, database.ErrReviewNotFound
	}
	return &f, nil
}

func (m *memoryStore) PruneMedia(context.Context) (int64, error) { return 0, nil }

type desk struct {
	t     *testing.T
	app   *fiber.App
	token string
}

func newDesk(t *testing.T, store controller.ReviewStore, config *models.Config) desk {
	t.Helper()
	app := fiber.New()
	app.Use(limiter.New(limiter.Config{Max: 30, Expiration: time.Minute, Next: middleware.SkipReviewLimit(config.ReviewKeyHash)}))
	SetupReviewRoutes(app.Group("/api"), store, config)
	token, err := util.GenerateJWT("owner", "owner@example.com", testJWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	return desk{t: t, app: app, token: token}
}

func testConfig() *models.Config {
	return &models.Config{JWT_SECRET: testJWTSecret, AdminPass: "x", ReviewKeyHash: digest([]byte(testReviewKey))}
}

func (d desk) call(method, path string, body any, headers ...string) (int, map[string]any, *http.Response, []byte) {
	d.t.Helper()
	var r io.Reader
	if raw, ok := body.([]byte); ok {
		r = bytes.NewReader(raw)
	} else if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, "/api/review"+path, r)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := d.app.Test(req, 20000)
	if err != nil {
		d.t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out, res, raw
}

func (d desk) owner(method, path string, body any) (int, map[string]any) {
	code, out, _, _ := d.call(method, path, body, "Authorization", "Bearer "+d.token)
	return code, out
}

func (d desk) client(method, path string, body any, headers ...string) (int, map[string]any) {
	code, out, _, _ := d.call(method, path, body, append([]string{middleware.ReviewKeyHeader, testReviewKey}, headers...)...)
	return code, out
}

// media is the address of a file, with the pass that comes with the list.
func (d desk) media(hash string) string {
	return "/media/" + hash + "?t=" + middleware.ReviewMediaToken(testJWTSecret, time.Now())
}

func (d desk) want(what string, got, want int) {
	d.t.Helper()
	if got != want {
		d.t.Fatalf("%s: got status %d, want %d", what, got, want)
	}
}

func post(id, revision string) map[string]any {
	return map[string]any{
		"id": id, "title": "A post", "platform": "Instagram", "format": "Carousel", "date": "2027-01-04",
		"parts": []string{"caption"}, "revision": revision, "article": "body " + revision,
	}
}

func onlyPost(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	posts := out["data"].(map[string]any)["posts"].([]any)
	if len(posts) != 1 {
		t.Fatalf("got %d posts, want 1", len(posts))
	}
	return posts[0].(map[string]any)
}

func stores(t *testing.T) map[string]controller.ReviewStore {
	out := map[string]controller.ReviewStore{
		"memory": &memoryStore{posts: map[string]models.ReviewPost{}, media: map[string]models.ReviewMediaFile{}},
	}
	if uri := os.Getenv("REVIEW_TEST_MONGODB_URI"); uri != "" {
		if err := database.ConnectDatabase("review_test_"+digest([]byte(time.Now().String()))[:8], uri); err != nil {
			t.Fatal(err)
		}
		_, _, db, err := mgm.DefaultConfigs()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Drop(context.Background()) })
		out["mongo"] = database.MongoReviewStore{}
	}
	return out
}

func TestReviewDecisionBelongsToOneVersion(t *testing.T) {
	for name, store := range stores(t) {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, store, testConfig())
			code, _ := d.client("POST", "/sync", map[string]any{"posts": []any{post("D1-IG", "r1")}})
			d.want("sync", code, 200)

			code, _ = d.owner("PUT", "/posts/D1-IG/decision", map[string]string{"status": "approved", "revision": "r1"})
			d.want("approve", code, 200)
			_, out := d.owner("GET", "/posts", nil)
			if p := onlyPost(t, out); p["status"] != "approved" || p["article"] != "body r1" {
				t.Fatalf("after approve: %v", p)
			}

			// The same content again must not lose the answer.
			d.client("POST", "/sync", map[string]any{"posts": []any{post("D1-IG", "r1")}})
			_, out = d.client("GET", "/decisions", nil)
			if p := onlyPost(t, out); p["status"] != "approved" {
				t.Fatalf("after an unchanged sync: %v", p)
			}

			// New content has to be looked at again, and the old answer stays visible.
			next := post("D1-IG", "r2")
			delete(next, "article")
			d.client("POST", "/sync", map[string]any{"posts": []any{next}})
			_, out = d.owner("GET", "/posts", nil)
			p := onlyPost(t, out)
			if p["status"] != "pending" || p["decision"].(map[string]any)["status"] != "approved" {
				t.Fatalf("after a changed sync: %v", p)
			}
			if a, ok := p["article"]; ok && a != "" {
				t.Fatalf("the old article is still there: %v", a)
			}

			code, _ = d.owner("PUT", "/posts/D1-IG/decision", map[string]string{"status": "approved", "revision": "r1"})
			d.want("approve an old version", code, 409)
			code, _ = d.owner("PUT", "/posts/NOPE/decision", map[string]string{"status": "approved", "revision": "r1"})
			d.want("approve an unknown post", code, 404)

			code, _ = d.owner("PUT", "/posts/D1-IG/decision", map[string]string{"status": "changes", "comment": "  shorter  ", "revision": "r2"})
			d.want("ask for changes", code, 200)
			_, out = d.client("GET", "/decisions", nil)
			p = onlyPost(t, out)
			if p["decision"].(map[string]any)["comment"] != "shorter" || len(p["history"].([]any)) != 2 {
				t.Fatalf("decision: %v", p)
			}

			code, out = d.client("POST", "/remove", map[string]any{"ids": []string{"D1-IG", "GONE"}})
			d.want("remove", code, 200)
			if n := out["data"].(map[string]any)["posts"]; n != float64(1) {
				t.Fatalf("removed %v posts, want 1", n)
			}
		})
	}
}

func TestReviewMedia(t *testing.T) {
	for name, store := range stores(t) {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, store, testConfig())
			file := []byte("0123456789")
			hash := digest(file)

			_, out := d.client("POST", "/media/missing", map[string]any{"hashes": []string{hash}})
			if m := out["data"].(map[string]any)["missing"].([]any); len(m) != 1 {
				t.Fatalf("missing: %v", m)
			}
			code, _ := d.client("PUT", "/media/"+hash, file, "Content-Type", "video/mp4")
			d.want("upload", code, 201)
			code, _ = d.client("PUT", "/media/"+digest([]byte("other")), file, "Content-Type", "video/mp4")
			d.want("upload under a wrong hash", code, 400)
			code, _ = d.client("PUT", "/media/"+hash, file, "Content-Type", "text/html")
			d.want("upload html", code, 400)
			_, out = d.client("POST", "/media/missing", map[string]any{"hashes": []string{hash}})
			if m := out["data"].(map[string]any)["missing"].([]any); len(m) != 0 {
				t.Fatalf("missing after upload: %v", m)
			}

			for _, tc := range []struct {
				header, body, contentRange string
				code                       int
			}{
				{"", "0123456789", "", 200},
				{"bytes=0-1", "01", "bytes 0-1/10", 206},
				{"bytes=4-", "456789", "bytes 4-9/10", 206},
				{"bytes=8-99", "89", "bytes 8-9/10", 206},
				{"bytes=-3", "789", "bytes 7-9/10", 206},
				{"bytes=10-", "Requested Range Not Satisfiable", "bytes */10", 416},
				{"bytes=0-1,3-4", "0123456789", "", 200},
				{"bytes=5-2", "0123456789", "", 200},
				{"nonsense", "0123456789", "", 200},
			} {
				code, _, res, raw := d.call("GET", d.media(hash), nil, "Range", tc.header)
				if code != tc.code || string(raw) != tc.body || res.Header.Get("Content-Range") != tc.contentRange {
					t.Errorf("Range %q: %d %q %q", tc.header, code, raw, res.Header.Get("Content-Range"))
				}
			}
			code, _, _, _ = d.call("GET", d.media(digest([]byte("other"))), nil)
			d.want("unknown media", code, 404)

			// A file uploaded a moment ago survives a cleanup even with no post yet.
			d.client("POST", "/remove", map[string]any{"ids": []string{}})
			code, _, _, _ = d.call("GET", d.media(hash), nil)
			d.want("fresh media after cleanup", code, 200)
		})
	}
}

func TestReviewAccess(t *testing.T) {
	store := &memoryStore{posts: map[string]models.ReviewPost{}, media: map[string]models.ReviewMediaFile{}}
	d := newDesk(t, store, testConfig())
	d.client("POST", "/sync", map[string]any{"posts": []any{post("D1-IG", "r1")}})
	approve := map[string]string{"status": "approved", "revision": "r1"}

	code, _, _, _ := d.call("GET", "/posts", nil)
	d.want("list without a login", code, 401)
	code, _ = d.client("GET", "/posts", nil)
	d.want("list with the sync key", code, 401)
	code, _ = d.client("PUT", "/posts/D1-IG/decision", approve)
	d.want("approve with the sync key", code, 401)
	code, _ = d.owner("POST", "/sync", map[string]any{"posts": []any{post("D1-IG", "r9")}})
	d.want("sync with the admin login", code, 401)
	code, _, _, _ = d.call("GET", "/decisions", nil, middleware.ReviewKeyHeader, "wrong")
	d.want("decisions with a wrong key", code, 401)

	for what, body := range map[string]any{
		"unknown status":        map[string]string{"status": "maybe", "revision": "r1"},
		"no revision":           map[string]string{"status": "approved"},
		"changes with no note":  map[string]string{"status": "changes", "comment": " ", "revision": "r1"},
		"a note that is a book": map[string]string{"status": "changes", "comment": strings.Repeat("a", 2001), "revision": "r1"},
	} {
		code, _ = d.owner("PUT", "/posts/D1-IG/decision", body)
		d.want(what, code, 400)
	}
	for what, change := range map[string][2]any{
		"bad id":    {"id", "../x"},
		"bad date":  {"date", "4 January"},
		"bad media": {"media", []map[string]string{{"hash": "https://example.com/x.png"}}},
		"no title":  {"title", ""},
	} {
		p := post("D2-IG", "r1")
		p[change[0].(string)] = change[1]
		code, _ = d.client("POST", "/sync", map[string]any{"posts": []any{p}})
		d.want("sync: "+what, code, 400)
	}
}

func TestReviewLateAnswerLoses(t *testing.T) {
	for name, store := range stores(t) {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, store, testConfig())
			d.client("POST", "/sync", map[string]any{"posts": []any{post("D1-IG", "r1")}})
			answer := func(status, previous string) (int, string) {
				code, out := d.owner("PUT", "/posts/D1-IG/decision", map[string]string{"status": status, "revision": "r1", "previous": previous})
				if code != 200 {
					return code, ""
				}
				time.Sleep(2 * time.Millisecond) // answers are told apart by the millisecond
				return code, out["data"].(map[string]any)["decided_at"].(string)
			}
			code, first := answer("approved", "")
			d.want("the first answer", code, 200)
			code, second := answer("pending", first)
			d.want("undo", code, 200)
			code, _ = answer("denied", second)
			d.want("deny", code, 200)

			for what, previous := range map[string]string{"sent before any answer": "", "sent after the first": first} {
				code, _ = answer("approved", previous)
				d.want("a late approve "+what, code, 409)
			}
			code, _ = answer("approved", "yesterday")
			d.want("a bad time", code, 400)
			_, out := d.owner("GET", "/posts", nil)
			if p := onlyPost(t, out); p["status"] != "denied" {
				t.Fatalf("the last answer did not stay: %v", p["status"])
			}
		})
	}
}

func TestReviewMediaNeedsPass(t *testing.T) {
	file := []byte("a draft picture")
	hash := digest(file)
	store := &memoryStore{posts: map[string]models.ReviewPost{}, media: map[string]models.ReviewMediaFile{hash: {Hash: hash, Type: "image/png", Data: file}}}
	d := newDesk(t, store, testConfig())

	_, out := d.owner("GET", "/posts", nil)
	pass := out["data"].(map[string]any)["media_token"].(string)
	now := time.Now()
	stamp, signature, _ := strings.Cut(pass, ".")
	later, _ := strconv.ParseInt(stamp, 10, 64)

	for what, tc := range map[string]struct {
		pass string
		code int
	}{
		"the pass from the list":    {pass, 200},
		"yesterday's pass":          {middleware.ReviewMediaToken(testJWTSecret, now.Add(-24*time.Hour)), 200},
		"no pass":                   {"", 401},
		"an old pass":               {middleware.ReviewMediaToken(testJWTSecret, now.Add(-72*time.Hour)), 401},
		"a pass with another key":   {middleware.ReviewMediaToken("another secret", now), 401},
		"a pass with a longer life": {fmt.Sprintf("%d.%s", later+86400, signature), 401},
		"no signature":              {stamp, 401},
		"nonsense":                  {"x.y", 401},
	} {
		code, _, _, raw := d.call("GET", "/media/"+hash+"?t="+tc.pass, nil)
		d.want(what, code, tc.code)
		if (code == 200) != (string(raw) == string(file)) {
			t.Errorf("%s: status %d came with %q", what, code, raw)
		}
	}
	code, _, _, _ := d.call("GET", "/media/"+hash, nil, middleware.ReviewKeyHeader, testReviewKey)
	d.want("the sync client", code, 200)
}

func TestReviewRateLimit(t *testing.T) {
	store := &memoryStore{posts: map[string]models.ReviewPost{}, media: map[string]models.ReviewMediaFile{}}
	d := newDesk(t, store, testConfig())
	for range 60 {
		code, _ := d.client("GET", "/decisions", nil)
		d.want("sync client", code, 200)
		code, _, _, _ = d.call("GET", d.media(digest([]byte("x"))), nil)
		d.want("image read", code, 404)
	}
	last := 0
	for range 31 {
		last, _, _, _ = d.call("GET", "/decisions", nil, middleware.ReviewKeyHeader, "guess")
	}
	d.want("guessing the key", last, 429)
}

func TestReviewStaysOffWithoutSecrets(t *testing.T) {
	config := testConfig()
	config.JWT_SECRET = ""
	d := newDesk(t, &memoryStore{}, config)
	code, _ := d.client("GET", "/decisions", nil)
	d.want("no JWT secret", code, 404)

	config = testConfig()
	config.ReviewKeyHash = ""
	d = newDesk(t, &memoryStore{}, config)
	code, _, _, _ = d.call("GET", "/decisions", nil, middleware.ReviewKeyHeader, "")
	d.want("no review key configured", code, 401)
}
