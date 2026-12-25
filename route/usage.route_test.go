package route

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/MishraShardendu22/controller"
	"github.com/MishraShardendu22/database"
	"github.com/MishraShardendu22/middleware"
	"github.com/MishraShardendu22/models"
	"github.com/gofiber/fiber/v2"
	"github.com/kamva/mgm/v3"
)

const testUsageKey = "usage-key-for-tests"

// memoryUsage mirrors MongoUsageStore. The same tests run against a real
// MongoDB when REVIEW_TEST_MONGODB_URI is set.
type memoryUsage struct{ stored *models.ClaudeUsage }

func (m *memoryUsage) Get(context.Context) (*models.ClaudeUsage, error) {
	if m.stored == nil {
		return nil, database.ErrUsageNotFound
	}
	return m.stored, nil
}

func (m *memoryUsage) Put(_ context.Context, u models.ClaudeUsage, old *models.ClaudeUsage) error {
	if (m.stored == nil) != (old == nil) || (old != nil && !m.stored.UpdatedAt.Equal(old.UpdatedAt)) {
		return database.ErrUsageStale
	}
	m.stored = &u
	return nil
}

func usageApp(t *testing.T) (*fiber.App, controller.UsageStore) {
	t.Helper()
	var store controller.UsageStore = &memoryUsage{}
	if uri := os.Getenv("REVIEW_TEST_MONGODB_URI"); uri != "" {
		if err := database.ConnectDatabase("usage_test", uri); err != nil {
			t.Fatal(err)
		}
		_, _, db, err := mgm.DefaultConfigs()
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Drop(context.Background()); err != nil {
			t.Fatal(err)
		}
		store = database.MongoUsageStore{}
	}
	app := fiber.New()
	SetupUsageRoutes(app.Group("/api"), store, digest([]byte(testUsageKey)))
	return app, store
}

const usageV1 = `{"updatedAt":"2026-12-24T21:20:12Z","firstSessionDate":"2026-08-27T07:07:15.827Z",
 "totals":{"tokens":1,"sessions":2,"messages":10},
 "models":{"opus":{"inputTokens":1,"outputTokens":2,"cacheReadInputTokens":144586418000,"cacheCreationInputTokens":4}},
 "daily":[{"date":"2026-12-24","messages":10,"sessions":2,"toolCalls":3,"tokensByModel":{"opus":144586418007}}]}`

const usageV2 = `{"updatedAt":"2026-12-25T18:20:00.123456Z","firstSessionDate":"2026-08-27T07:07:15.827Z",
 "totals":{"sessions":3,"messages":15},
 "models":{"opus":{"inputTokens":1,"outputTokens":12,"cacheReadInputTokens":144586418000,"cacheCreationInputTokens":4}},
 "daily":[{"date":"2026-12-24","messages":10,"sessions":2,"toolCalls":3,"tokensByModel":{"opus":144586418007}},
 {"date":"2026-12-25","messages":5,"sessions":1,"toolCalls":0,"tokensByModel":{"opus":10}}]}`

func putUsage(t *testing.T, app *fiber.App, key, previous, usage string) int {
	t.Helper()
	body := `{"previous":` + previous + `,"usage":` + usage + `}`
	req := httptest.NewRequest(http.MethodPut, "/api/claude/usage", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.UsageKeyHeader, key)
	res, err := app.Test(req, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode
}

func getUsage(t *testing.T, app *fiber.App) (int, models.ClaudeUsage) {
	t.Helper()
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/claude/usage", nil), 10_000)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body struct{ Data models.ClaudeUsage }
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, body.Data
}

func wantStatus(t *testing.T, what string, got, want int) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %d, want %d", what, got, want)
	}
}

func TestUsageIsOneRecordThatOnlyGrows(t *testing.T) {
	app, _ := usageApp(t)
	status, _ := getUsage(t, app)
	wantStatus(t, "read before the first update", status, 404)
	wantStatus(t, "create", putUsage(t, app, testUsageKey, "null", usageV1), 200)
	wantStatus(t, "create twice", putUsage(t, app, testUsageKey, "null", usageV2), 409)

	status, got := getUsage(t, app)
	wantStatus(t, "read", status, 200)
	if got.Totals.Tokens != 144586418007 {
		t.Fatalf("the server must compute the total, got %d", got.Totals.Tokens)
	}

	wantStatus(t, "update", putUsage(t, app, testUsageKey, `"2026-12-24T21:20:12Z"`, usageV2), 200)
	wantStatus(t, "same update again", putUsage(t, app, testUsageKey, `"2026-12-24T21:20:12Z"`, usageV2), 409)
	_, got = getUsage(t, app)
	if got.Totals.Tokens != 144586418017 || len(got.Daily) != 2 {
		t.Fatalf("unexpected record after the update: %+v", got)
	}

	if os.Getenv("REVIEW_TEST_MONGODB_URI") != "" {
		n, err := mgm.CollectionByName("claude_usage").CountDocuments(context.Background(), map[string]any{})
		if err != nil || n != 1 {
			t.Fatalf("want exactly one document, got %d (%v)", n, err)
		}
	}
}

func TestUsageRefusesLosses(t *testing.T) {
	lost := map[string][2]string{
		"day":      {`{"date":"2026-12-24","messages":10`, `{"date":"2026-12-23","messages":10`},
		"sessions": {`"sessions":3,"messages":15}`, `"sessions":1,"messages":15}`},
		"messages": {`"sessions":3,"messages":15}`, `"sessions":3,"messages":9}`},
		"tool use": {`"toolCalls":3`, `"toolCalls":2`},
	}
	for what, change := range lost {
		app, _ := usageApp(t)
		wantStatus(t, "create", putUsage(t, app, testUsageKey, "null", usageV1), 200)
		changed := bytes.Replace([]byte(usageV2), []byte(change[0]), []byte(change[1]), 1)
		if string(changed) == usageV2 {
			t.Fatalf("%s: the test changes nothing", what)
		}
		wantStatus(t, what, putUsage(t, app, testUsageKey, `"2026-12-24T21:20:12Z"`, string(changed)), 422)
	}
}

func TestUsageRefusesBadRecords(t *testing.T) {
	app, _ := usageApp(t)
	wantStatus(t, "empty", putUsage(t, app, testUsageKey, "null", `{}`), 400)
	wantStatus(t, "not JSON", putUsage(t, app, testUsageKey, "null", `{`), 400)
	unequal := bytes.Replace([]byte(usageV1), []byte(`"outputTokens":2`), []byte(`"outputTokens":3`), 1)
	wantStatus(t, "days and models disagree", putUsage(t, app, testUsageKey, "null", string(unequal)), 400)
}

func TestUsageUpdateNeedsTheKey(t *testing.T) {
	app, _ := usageApp(t)
	for _, key := range []string{"", "wrong", digest([]byte(testUsageKey))} {
		wantStatus(t, "key "+key, putUsage(t, app, key, "null", usageV1), 401)
	}
	status, _ := getUsage(t, app)
	wantStatus(t, "nothing stored", status, 404)
}
