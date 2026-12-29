package metadata

import (
	"Shoka/internal/database/sqlc"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// ApplyImagesetMetadata writes a metadata result into an imageset row.
// Scalars and JSON relation arrays are overwritten when present; nil slices
// leave the stored array unchanged, while non-nil empty slices clear it.
// The scanner owns page_count and file metadata, so they are never touched.
func ApplyImagesetMetadata(ctx context.Context, queries *sqlc.Queries, db *sql.DB, imagesetID string, result *Result) error {
	if result == nil {
		return errors.New("apply imageset metadata: nil result")
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op once committed

	qtx := queries.WithTx(tx)

	artists, tags, err := normalizeMetadataRelations(ctx, qtx, result)
	if err != nil {
		return err
	}

	params := sqlc.ApplyImagesetMetadataParams{
		ID:          imagesetID,
		Title:       result.Title,
		Summary:     result.Summary,
		Language:    result.Language,
		Category:    result.Category,
		ReleaseDate: result.ReleaseDate,
		Artists:     optionalJSON(artists),
		Tags:        optionalJSON(tags),
		Parodies:    optionalJSON(result.Parodies),
		Circles:     optionalJSON(result.Circles),
		Characters:  optionalJSON(result.Characters),
		Urls:        optionalJSON(NormalizeURLs(result.URLs)),
	}

	if err := qtx.ApplyImagesetMetadata(ctx, params); err != nil {
		return fmt.Errorf("update imageset metadata: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}

	return nil
}

// optionalJSON marshals a non-nil slice to JSON; nil stays SQL NULL so
// COALESCE leaves the stored column untouched.
func optionalJSON(values []string) *string {
	if values == nil {
		return nil
	}

	// []string marshaling cannot fail; the blank error keeps the helper free
	// of an unreachable error branch.
	data, _ := json.Marshal(values)
	encoded := string(data)

	return &encoded
}
