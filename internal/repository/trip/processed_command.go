package trip

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Argon573/template/internal/domain/command"
)

func (r *Repository) IsCommandProcessed(ctx context.Context, commandID uuid.UUID) (bool, error) {
	var exists bool
	if err := r.db(ctx).QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM processed_commands WHERE command_id = $1)",
		commandID,
	).Scan(&exists); err != nil {
		return false, fmt.Errorf("check processed command: %w", err)
	}
	return exists, nil
}

func (r *Repository) SaveProcessedCommand(ctx context.Context, commandID, tripID uuid.UUID) error {
	query, args, err := psql.
		Insert("processed_commands").
		Columns("command_id", "trip_id").
		Values(commandID, tripID).
		ToSql()
	if err != nil {
		return fmt.Errorf("build save processed command query: %w", err)
	}
	if _, err := r.db(ctx).Exec(ctx, query, args...); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return command.ErrAlreadyProcessed
		}
		return fmt.Errorf("save processed command: %w", err)
	}
	return nil
}
