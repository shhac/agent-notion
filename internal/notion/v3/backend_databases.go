// V3 backend — Databases section: list, get, query, and schema, plus the
// requireCollection resolver shared by them.

package v3

import (
	"context"
	"fmt"

	"github.com/shhac/agent-notion/internal/notion"
)

// ListDatabases finds database blocks via search and pairs each with its
// collection.
func (b *Backend) ListDatabases(ctx context.Context, params notion.ListParams) (notion.Paginated[notion.DatabaseListItem], error) {
	resp, err := b.Client.Search(ctx, SearchParams{Query: "", Limit: orInt(params.Limit, 50)})
	if err != nil {
		return notion.Paginated[notion.DatabaseListItem]{}, err
	}

	items := []notion.DatabaseListItem{}
	for _, hit := range resp.Results {
		block, ok := resp.RecordMap.GetBlock(hit.ID)
		if !ok || !isDatabaseBlock(block) {
			continue
		}

		var collection *Collection
		if collectionID := blockCollectionID(resp.RecordMap, block.ID); collectionID != "" {
			if c, ok := resp.RecordMap.GetCollection(collectionID); ok {
				collection = c
			}
		} else if c, ok := resp.RecordMap.FirstCollection(); ok {
			collection = c
		}
		if collection != nil {
			items = append(items, ToDatabaseListItem(collection, block.ID))
		}
	}

	return notion.Paginated[notion.DatabaseListItem]{Items: items, HasMore: false}, nil
}

// requireCollection loads a database block and resolves its collection,
// failing with the shared not-found message. The record map is returned for
// callers that also need view IDs.
func (b *Backend) requireCollection(ctx context.Context, id string) (*Collection, RecordMap, error) {
	resp, lpErr := b.Client.LoadPageChunk(ctx, LoadPageChunkParams{PageID: id, Limit: 1})
	if lpErr == nil {
		collection, err := b.resolveCollection(ctx, id, resp.RecordMap)
		if err != nil {
			return nil, nil, err
		}
		if collection != nil {
			return collection, resp.RecordMap, nil
		}
	}

	// The id did not resolve to a database block. It may be a collection id
	// itself — what a database row reports as its parent.id — which
	// loadPageChunk cannot resolve (and may reject outright). Load the
	// collection directly so that id round-trips into database get/query/schema.
	collection, cErr := b.collectionByID(ctx, id)
	if collection != nil {
		return collection, RecordMap{}, nil
	}

	// Surface the most specific failure rather than masking it as not-found: the
	// primary loadPageChunk error first, then a genuine collection-load error.
	switch {
	case lpErr != nil:
		return nil, nil, lpErr
	case cErr != nil:
		return nil, nil, cErr
	default:
		return nil, nil, fmt.Errorf("Database not found: %s", id)
	}
}

// GetDatabase resolves a database's collection and returns its detail.
func (b *Backend) GetDatabase(ctx context.Context, id string) (notion.DatabaseDetail, error) {
	collection, _, err := b.requireCollection(ctx, id)
	if err != nil {
		return notion.DatabaseDetail{}, err
	}
	return ToDatabaseDetail(collection, id), nil
}

// QueryDatabase resolves the collection + view, runs the query, and maps rows.
func (b *Backend) QueryDatabase(ctx context.Context, params notion.QueryDatabaseParams) (notion.Paginated[notion.QueryRow], error) {
	empty := notion.Paginated[notion.QueryRow]{}

	collection, rm, err := b.requireCollection(ctx, params.ID)
	if err != nil {
		return empty, err
	}

	viewID, err := b.resolveViewID(ctx, rm, params.ID, collection)
	if err != nil {
		return empty, err
	}
	if viewID == "" {
		return empty, fmt.Errorf("No view found for database: %s", params.ID)
	}

	qp := QueryCollectionParams{
		CollectionID:     collection.ID,
		CollectionViewID: viewID,
		Limit:            orInt(params.Limit, 50),
		Filter:           params.Filter,
		Sort:             params.Sort,
	}

	result, err := b.Client.QueryCollection(ctx, qp)
	if err != nil {
		return empty, err
	}

	items := []notion.QueryRow{}
	for _, blockID := range result.BlockIDs {
		rowBlock, ok := result.RecordMap.GetBlock(blockID)
		if !ok {
			continue
		}
		items = append(items, ToQueryRow(rowBlock, collection.Schema))
	}

	return notion.Paginated[notion.QueryRow]{Items: items, HasMore: false}, nil
}

// GetDatabaseSchema resolves a database's collection and returns its schema.
func (b *Backend) GetDatabaseSchema(ctx context.Context, id string) (notion.DatabaseSchema, error) {
	collection, _, err := b.requireCollection(ctx, id)
	if err != nil {
		return notion.DatabaseSchema{}, err
	}
	return ToDatabaseSchema(collection, id), nil
}

// resolveViewID finds a collection_view id for a query: the queried block's own
// views (when the id was a collection_view block), else any collection_view in
// the record map, else — for a bare collection id, whose query record map holds
// no views — the collection's parent block's first view. Returns "" (no error)
// when none can be resolved.
func (b *Backend) resolveViewID(ctx context.Context, rm RecordMap, id string, collection *Collection) (string, error) {
	if vids := blockViewIDs(rm, id); len(vids) > 0 {
		return vids[0], nil
	}
	if vid, ok := rm.FirstCollectionViewID(); ok {
		return vid, nil
	}
	return b.viewForCollection(ctx, collection)
}

// viewForCollection resolves a collection_view id for a collection whose
// view-bearing block was absent from the query's record map — the case where
// the caller passed a bare collection id. It loads the collection's parent
// block (the collection_view_page for a full-page database) and returns its
// first view. Returns "" (no error) when no view can be resolved.
func (b *Backend) viewForCollection(ctx context.Context, collection *Collection) (string, error) {
	if collection == nil || collection.ParentTable != "block" || collection.ParentID == "" {
		return "", nil
	}
	resp, err := b.Client.SyncRecordValues(ctx, []SyncRequest{{Pointer: SyncPointer{ID: collection.ParentID, Table: "block"}, Version: 0}})
	if err != nil {
		return "", err
	}
	if vids := blockViewIDs(resp.RecordMap, collection.ParentID); len(vids) > 0 {
		return vids[0], nil
	}
	return "", nil
}

// blockViewIDs reads a block's view_ids (set on collection_view blocks).
func blockViewIDs(rm RecordMap, id string) []string {
	block, ok := rm.GetBlock(id)
	if !ok {
		return nil
	}
	return block.ViewIDs
}
