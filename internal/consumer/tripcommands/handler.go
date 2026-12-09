package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Argon573/template/internal/domain/command"
	domain "github.com/Argon573/template/internal/domain/trip"
)

type Result string

const (
	ResultOK        Result = "ok"
	ResultDuplicate Result = "duplicate"
)

type Coordinates struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type CreateTripCommand struct {
	CommandID  string      `json:"command_id"`
	UserID     string      `json:"user_id"`
	DriverID   string      `json:"driver_id"`
	StartPoint Coordinates `json:"start_point"`
	EndPoint   Coordinates `json:"end_point"`
	Price      int64       `json:"price"`
	IssuedAt   time.Time   `json:"issued_at"`
}

type createUsecase interface {
	Execute(ctx context.Context, params domain.CreateParams) (*domain.Trip, error)
}

type repository interface {
	IsCommandProcessed(ctx context.Context, commandID uuid.UUID) (bool, error)
	SaveProcessedCommand(ctx context.Context, commandID, tripID uuid.UUID) error
}

type txManager interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}

type Handler struct {
	create     createUsecase
	repository repository
	tx         txManager
}

func NewHandler(create createUsecase, repository repository, tx txManager) *Handler {
	return &Handler{create: create, repository: repository, tx: tx}
}

func (h *Handler) Process(ctx context.Context, body []byte) (Result, error) {
	commandID, params, err := decode(body)
	if err != nil {
		return "", err
	}

	err = h.tx.Do(ctx, func(ctx context.Context) error {
		processed, err := h.repository.IsCommandProcessed(ctx, commandID)
		if err != nil {
			return fmt.Errorf("check command: %w", err)
		}
		if processed {
			return command.ErrAlreadyProcessed
		}

		created, err := h.create.Execute(ctx, params)
		if err != nil {
			return fmt.Errorf("create trip: %w", err)
		}
		if err := h.repository.SaveProcessedCommand(ctx, commandID, created.ID); err != nil {
			return fmt.Errorf("save command: %w", err)
		}
		return nil
	})
	if errors.Is(err, command.ErrAlreadyProcessed) {
		return ResultDuplicate, nil
	}
	if err != nil {
		return "", err
	}
	return ResultOK, nil
}

func decode(body []byte) (uuid.UUID, domain.CreateParams, error) {
	var value CreateTripCommand
	if err := json.Unmarshal(body, &value); err != nil {
		return uuid.Nil, domain.CreateParams{}, fmt.Errorf("decode command: %w", err)
	}
	commandID, err := parseUUID("command_id", value.CommandID)
	if err != nil {
		return uuid.Nil, domain.CreateParams{}, err
	}
	userID, err := parseUUID("user_id", value.UserID)
	if err != nil {
		return uuid.Nil, domain.CreateParams{}, err
	}
	driverID, err := parseUUID("driver_id", value.DriverID)
	if err != nil {
		return uuid.Nil, domain.CreateParams{}, err
	}
	startPoint, err := domain.NewCoordinates(value.StartPoint.Latitude, value.StartPoint.Longitude)
	if err != nil {
		return uuid.Nil, domain.CreateParams{}, &domain.ValidationErr{Field: "start_point", Reason: err.Error()}
	}
	endPoint, err := domain.NewCoordinates(value.EndPoint.Latitude, value.EndPoint.Longitude)
	if err != nil {
		return uuid.Nil, domain.CreateParams{}, &domain.ValidationErr{Field: "end_point", Reason: err.Error()}
	}
	if value.Price < 0 {
		return uuid.Nil, domain.CreateParams{}, &domain.ValidationErr{Field: "price", Reason: "cannot be negative"}
	}
	if value.IssuedAt.IsZero() {
		return uuid.Nil, domain.CreateParams{}, &domain.ValidationErr{Field: "issued_at", Reason: "is required"}
	}
	return commandID, domain.CreateParams{
		UserID:     userID,
		DriverID:   driverID,
		StartPoint: *startPoint,
		EndPoint:   *endPoint,
		Price:      value.Price,
	}, nil
}

func parseUUID(field, value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &domain.ValidationErr{Field: field, Reason: "must be a non-empty UUID"}
	}
	return id, nil
}
