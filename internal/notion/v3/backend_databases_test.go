package v3

import (
	"strings"
	"testing"

	"github.com/shhac/agent-notion/internal/mocknotion"
)

// =============================================================================
// isDatabase
// =============================================================================

// =============================================================================
// getDatabase / getDatabaseSchema / listDatabases
// =============================================================================

func dbBlockAndCollection(schema map[string]any) map[string]map[string]any {
	return map[string]map[string]any{
		"block":      {"db-1": mocknotion.BlockEntity("db-1", "collection_view_page", map[string]any{"collection_id": "col-1"})},
		"collection": {"col-1": collectionEntity("col-1", "Tasks", schema)},
	}
}

func TestBackendGetDatabase(t *testing.T) {
	t.Run("resolves collection", func(t *testing.T) {
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(dbBlockAndCollection(map[string]any{
			"title": map[string]any{"name": "Name", "type": "title"},
			"abc1":  map[string]any{"name": "Status", "type": "select"},
		})))
		b := newBackend(t, s)
		res, err := b.GetDatabase(ctx(), "db-1")
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != "db-1" || res.Title != "Tasks" {
			t.Errorf("res = %#v", res)
		}
		if _, ok := res.Properties["Name"]; !ok {
			t.Errorf("missing Name property: %#v", res.Properties)
		}
		if _, ok := res.Properties["Status"]; !ok {
			t.Errorf("missing Status property: %#v", res.Properties)
		}
	})

	t.Run("accepts a collection id", func(t *testing.T) {
		// A database row reports its parent.id as the collection id, which
		// loadPageChunk cannot resolve to a block. Loading it directly as a
		// collection lets that id round-trip into database get.
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{"block": {}}))
		s.HandleBody("syncRecordValuesMain", mocknotion.RecordMapBody(map[string]map[string]any{
			"collection": {"col-1": collectionEntity("col-1", "Tasks", map[string]any{
				"title": map[string]any{"name": "Name", "type": "title"},
			})},
		}))
		b := newBackend(t, s)
		res, err := b.GetDatabase(ctx(), "col-1")
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != "col-1" || res.Title != "Tasks" {
			t.Errorf("res = %#v", res)
		}
	})

	t.Run("not found errors", func(t *testing.T) {
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{
			"block": {"page-1": mocknotion.BlockEntity("page-1", "page", nil)},
		}))
		s.HandleBody("syncRecordValuesMain", mocknotion.RecordMapBody(map[string]map[string]any{}))
		b := newBackend(t, s)
		if _, err := b.GetDatabase(ctx(), "page-1"); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestBackendGetDatabaseSchema(t *testing.T) {
	s := mocknotion.New()
	s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(dbBlockAndCollection(map[string]any{
		"title": map[string]any{"name": "Name", "type": "title"},
		"abc1": map[string]any{"name": "Tags", "type": "multi_select", "options": []any{
			map[string]any{"id": "o1", "value": "Frontend"},
			map[string]any{"id": "o2", "value": "Backend"},
		}},
	})))
	b := newBackend(t, s)
	res, err := b.GetDatabaseSchema(ctx(), "db-1")
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "db-1" || res.Title != "Tasks" || len(res.Properties) != 2 {
		t.Fatalf("res = %#v", res)
	}
	tags := findSchemaProp(res.Properties, "Tags")
	if tags == nil {
		t.Fatal("Tags property missing")
	}
	eq(t, tags.Options, []string{"Frontend", "Backend"})
}

func TestBackendListDatabases(t *testing.T) {
	s := mocknotion.New()
	s.HandleBody("search", searchBody([]string{"p1", "db-1"}, map[string]map[string]any{
		"block": {
			"p1":   mocknotion.BlockEntity("p1", "page", map[string]any{"properties": map[string]any{"title": rtv("Page")}}),
			"db-1": mocknotion.BlockEntity("db-1", "collection_view_page", map[string]any{"collection_id": "col-1", "properties": map[string]any{"title": rtv("My DB")}}),
		},
		"collection": {"col-1": collectionEntity("col-1", "My DB", map[string]any{"title": map[string]any{"name": "Name", "type": "title"}})},
	}))
	b := newBackend(t, s)
	res, err := b.ListDatabases(ctx(), notionList())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != "db-1" || res.Items[0].Title != "My DB" {
		t.Errorf("items = %#v", res.Items)
	}
}

// TestBackendDatabaseCollectionIDFallback covers the collection-id fallback's
// error and edge branches — the production paths where loadPageChunk rejects a
// bare collection id outright, and where the fallback itself fails.
func TestBackendDatabaseCollectionIDFallback(t *testing.T) {
	// The motivating path: loadPageChunk rejects the collection id (Notion 500s
	// "Cannot find space id" for a non-page id), and the direct collection load
	// then resolves it.
	t.Run("get resolves after loadPageChunk errors", func(t *testing.T) {
		s := mocknotion.New()
		s.Handle("loadPageChunk", mocknotion.Response{Status: 500, Body: map[string]any{"message": "Cannot find space id"}})
		s.HandleBody("syncRecordValuesMain", mocknotion.RecordMapBody(map[string]map[string]any{
			"collection": {"col-1": collectionEntity("col-1", "Tasks", map[string]any{
				"title": map[string]any{"name": "Name", "type": "title"},
			})},
		}))
		b := newBackend(t, s)
		res, err := b.GetDatabase(ctx(), "col-1")
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != "col-1" || res.Title != "Tasks" {
			t.Errorf("res = %#v", res)
		}
	})

	// loadPageChunk errored and the id is not a collection either: surface the
	// original loadPageChunk error, not a generic not-found.
	t.Run("surfaces loadPageChunk error when not a collection", func(t *testing.T) {
		s := mocknotion.New()
		s.Handle("loadPageChunk", mocknotion.Response{Status: 500, Body: map[string]any{"message": "Cannot find space id"}})
		s.HandleBody("syncRecordValuesMain", mocknotion.RecordMapBody(map[string]map[string]any{}))
		b := newBackend(t, s)
		_, err := b.GetDatabase(ctx(), "bad-id")
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), "not found") {
			t.Errorf("want the original loadPageChunk error, got not-found: %v", err)
		}
	})

	// loadPageChunk succeeds but resolves nothing, and the direct collection
	// load then fails with a real error: surface it rather than masking it as
	// not-found.
	t.Run("surfaces collection-load error instead of masking as not-found", func(t *testing.T) {
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{"block": {}}))
		s.Handle("syncRecordValuesMain", mocknotion.Response{Status: 500, Body: map[string]any{"message": "backend unavailable"}})
		b := newBackend(t, s)
		_, err := b.GetDatabase(ctx(), "col-1")
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), "not found") {
			t.Errorf("want the surfaced collection-load error, got not-found: %v", err)
		}
	})

	t.Run("schema accepts a collection id", func(t *testing.T) {
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{"block": {}}))
		s.HandleBody("syncRecordValuesMain", mocknotion.RecordMapBody(map[string]map[string]any{
			"collection": {"col-1": collectionEntity("col-1", "Tasks", map[string]any{
				"title": map[string]any{"name": "Name", "type": "title"},
				"abc1":  map[string]any{"name": "Status", "type": "select"},
			})},
		}))
		b := newBackend(t, s)
		res, err := b.GetDatabaseSchema(ctx(), "col-1")
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != "col-1" || len(res.Properties) != 2 {
			t.Errorf("res = %#v", res)
		}
	})
}

// =============================================================================
// queryDatabase
// =============================================================================

func TestBackendQueryDatabase(t *testing.T) {
	t.Run("schema-mapped rows", func(t *testing.T) {
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{
			"block":      {"db-1": mocknotion.BlockEntity("db-1", "collection_view_page", map[string]any{"collection_id": "col-1", "view_ids": []any{"view-1"}})},
			"collection": {"col-1": collectionEntity("col-1", "Tasks", map[string]any{"title": map[string]any{"name": "Name", "type": "title"}, "abc1": map[string]any{"name": "Status", "type": "status"}})},
		}))
		s.HandleBody("queryCollection", queryBody([]string{"row-1"}, map[string]map[string]any{
			"block": {"row-1": mocknotion.BlockEntity("row-1", "page", map[string]any{"properties": map[string]any{"title": rtv("Task 1"), "abc1": rtv("Done")}})},
		}))
		b := newBackend(t, s)
		res, err := b.QueryDatabase(ctx(), notionQuery("db-1", nil, nil))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Items) != 1 || res.Items[0].ID != "row-1" {
			t.Fatalf("items = %#v", res.Items)
		}
		eq(t, res.Items[0].Properties, map[string]any{"Name": "Task 1", "Status": "Done"})

		body := lastBody(t, s, "queryCollection")
		if body["collection"].(map[string]any)["id"] != "col-1" {
			t.Errorf("collection id = %#v", body["collection"])
		}
		if body["collectionView"].(map[string]any)["id"] != "view-1" {
			t.Errorf("collectionView id = %#v", body["collectionView"])
		}
	})

	t.Run("accepts a collection id", func(t *testing.T) {
		// The row's parent.id is a collection id: load the collection directly,
		// then resolve its parent block for a view id so the query round-trips.
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{"block": {}}))
		s.Handle("syncRecordValuesMain",
			mocknotion.Response{Body: mocknotion.RecordMapBody(map[string]map[string]any{
				"collection": {"col-1": collectionEntity("col-1", "Tasks", map[string]any{
					"title": map[string]any{"name": "Name", "type": "title"},
				})},
			})},
			mocknotion.Response{Body: mocknotion.RecordMapBody(map[string]map[string]any{
				"block": {"parent-1": mocknotion.BlockEntity("parent-1", "collection_view_page", map[string]any{"collection_id": "col-1", "view_ids": []any{"view-1"}})},
			})},
		)
		s.HandleBody("queryCollection", queryBody([]string{"row-1"}, map[string]map[string]any{
			"block": {"row-1": mocknotion.BlockEntity("row-1", "page", map[string]any{"properties": map[string]any{"title": rtv("Task 1")}})},
		}))
		b := newBackend(t, s)
		res, err := b.QueryDatabase(ctx(), notionQuery("col-1", nil, nil))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Items) != 1 || res.Items[0].ID != "row-1" {
			t.Fatalf("items = %#v", res.Items)
		}
		body := lastBody(t, s, "queryCollection")
		if body["collection"].(map[string]any)["id"] != "col-1" {
			t.Errorf("collection id = %#v", body["collection"])
		}
		if body["collectionView"].(map[string]any)["id"] != "view-1" {
			t.Errorf("collectionView id = %#v", body["collectionView"])
		}
	})

	t.Run("passes filter and sort", func(t *testing.T) {
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{
			"block":      {"db-1": mocknotion.BlockEntity("db-1", "collection_view_page", map[string]any{"collection_id": "col-1", "view_ids": []any{"view-1"}})},
			"collection": {"col-1": collectionEntity("col-1", "Tasks", map[string]any{"title": map[string]any{"name": "Name", "type": "title"}})},
		}))
		s.HandleBody("queryCollection", queryBody(nil, map[string]map[string]any{}))
		b := newBackend(t, s)

		filter := map[string]any{"property": "Status", "value": "Done"}
		sort := map[string]any{"property": "Name", "direction": "ascending"}
		if _, err := b.QueryDatabase(ctx(), notionQuery("db-1", filter, sort)); err != nil {
			t.Fatal(err)
		}
		query2 := lastBody(t, s, "queryCollection")["query2"].(map[string]any)
		eq(t, query2["filter"], filter)
		eq(t, query2["sort"], sort)
	})

	// A collection resolved from a bare id whose parent is not a block yields no
	// view — the query fails cleanly rather than querying a wrong view.
	t.Run("collection parent is not a block errors with no view", func(t *testing.T) {
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{"block": {}}))
		s.HandleBody("syncRecordValuesMain", mocknotion.RecordMapBody(map[string]map[string]any{
			"collection": {"col-1": map[string]any{
				"id": "col-1", "version": 1, "name": []any{[]any{"Tasks"}},
				"schema":       map[string]any{"title": map[string]any{"name": "Name", "type": "title"}},
				"parent_id":    "space-1",
				"parent_table": "space",
			}},
		}))
		b := newBackend(t, s)
		if _, err := b.QueryDatabase(ctx(), notionQuery("col-1", nil, nil)); err == nil || !strings.Contains(err.Error(), "No view found") {
			t.Errorf("err = %v", err)
		}
	})

	// The collection's parent block exists but carries no view_ids — still no
	// view resolvable.
	t.Run("parent block without view ids errors with no view", func(t *testing.T) {
		s := mocknotion.New()
		s.HandleBody("loadPageChunk", mocknotion.PageChunkBody(map[string]map[string]any{"block": {}}))
		s.Handle("syncRecordValuesMain",
			mocknotion.Response{Body: mocknotion.RecordMapBody(map[string]map[string]any{
				"collection": {"col-1": collectionEntity("col-1", "Tasks", map[string]any{"title": map[string]any{"name": "Name", "type": "title"}})},
			})},
			mocknotion.Response{Body: mocknotion.RecordMapBody(map[string]map[string]any{
				"block": {"parent-1": mocknotion.BlockEntity("parent-1", "collection_view_page", map[string]any{"collection_id": "col-1"})},
			})},
		)
		b := newBackend(t, s)
		if _, err := b.QueryDatabase(ctx(), notionQuery("col-1", nil, nil)); err == nil || !strings.Contains(err.Error(), "No view found") {
			t.Errorf("err = %v", err)
		}
	})
}
