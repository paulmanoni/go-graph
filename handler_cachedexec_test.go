package graph

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/graphql-go/graphql"
)

func cachedExecHandler(t testing.TB, graphCtx *GraphContext) (http.HandlerFunc, *QueryASTCache) {
	t.Helper()
	if graphCtx == nil {
		graphCtx = &GraphContext{}
	}
	graphCtx.CachedExecution = true
	h := NewHTTP(graphCtx)
	return h, graphCtx.ValidationOptions.QueryCache
}

func postJSON(t testing.TB, h http.HandlerFunc, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestCachedExecutionServesRepeatQueries(t *testing.T) {
	h, cache := cachedExecHandler(t, nil)
	for i := 0; i < 3; i++ {
		w := postJSON(t, h, `{"query":"{ hello }"}`)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "world") {
			t.Fatalf("request %d: code=%d body=%s", i, w.Code, w.Body.String())
		}
	}
	if doc := cache.get("{ hello }"); doc == nil {
		t.Fatal("the query should be cached after the first request")
	}
	if n := len(cache.entries); n != 1 {
		t.Fatalf("one distinct query should mean one entry, got %d", n)
	}
}

func TestCachedExecutionVariablesAndOperationName(t *testing.T) {
	fields := graphql.Fields{
		"echo": &graphql.Field{
			Type: graphql.String,
			Args: graphql.FieldConfigArgument{"s": &graphql.ArgumentConfig{Type: graphql.String}},
			Resolve: func(p graphql.ResolveParams) (interface{}, error) {
				return p.Args["s"], nil
			},
		},
	}
	q := graphql.NewObject(graphql.ObjectConfig{Name: "Query", Fields: fields})
	schema, err := graphql.NewSchema(graphql.SchemaConfig{Query: q})
	if err != nil {
		t.Fatal(err)
	}
	h, _ := cachedExecHandler(t, &GraphContext{Schema: &schema})
	body := `{"query":"query A($s: String) { echo(s: $s) } query B { echo }","variables":{"s":"ping"},"operationName":"A"}`
	for i := 0; i < 2; i++ {
		w := postJSON(t, h, body)
		var out struct {
			Data map[string]string `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Data["echo"] != "ping" {
			t.Fatalf("request %d: body=%s err=%v", i, w.Body.String(), err)
		}
	}
}

func TestCachedExecutionCachesValidationVerdict(t *testing.T) {
	h, cache := cachedExecHandler(t, nil)
	for i := 0; i < 2; i++ {
		w := postJSON(t, h, `{"query":"{ nosuchfield }"}`)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "errors") {
			t.Fatalf("request %d should answer 200 with errors, got code=%d body=%s", i, w.Code, w.Body.String())
		}
	}
	errs, done := cache.spec("{ nosuchfield }", nil)
	_ = errs
	if done {
		t.Fatal("spec verdict is cached per schema pointer, nil lookup must miss")
	}
	if cache.get("{ nosuchfield }") == nil {
		t.Fatal("an invalid query's document should still be cached")
	}
}

func TestCachedExecutionMalformedQuery(t *testing.T) {
	h, cache := cachedExecHandler(t, nil)
	w := postJSON(t, h, `{"query":"{ hello"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "errors") {
		t.Fatalf("parse failures answer as graphql errors, got code=%d body=%s", w.Code, w.Body.String())
	}
	if cache.get("{ hello") != nil {
		t.Fatal("a query that does not parse is not cached")
	}
}

func TestCachedExecutionGetFallsBack(t *testing.T) {
	h, cache := cachedExecHandler(t, nil)
	req := httptest.NewRequest(http.MethodGet, "/graphql?query={hello}", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "world") {
		t.Fatalf("GET should fall back to the standard handler, got code=%d body=%s", w.Code, w.Body.String())
	}
	if cache.get("{hello}") != nil {
		t.Fatal("the fallback path does not populate the execution cache")
	}
}

func BenchmarkCachedExecution(b *testing.B) {
	h, _ := cachedExecHandler(b, nil)
	body := []byte(`{"query":"{ hello }"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/graphql", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
	}
}

func BenchmarkHandlerExecution(b *testing.B) {
	h := NewHTTP(&GraphContext{})
	body := []byte(`{"query":"{ hello }"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/graphql", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
	}
}

func BenchmarkCachedExecutionParallel(b *testing.B) {
	h, _ := cachedExecHandler(b, nil)
	body := []byte(`{"query":"{ hello }"}`)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodPost, "/graphql", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})
}
