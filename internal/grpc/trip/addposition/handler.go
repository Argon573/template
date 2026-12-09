package addposition

import (
	"context"

	domain "github.com/Argon573/template/internal/domain/trip"
	tripv1 "github.com/Argon573/template/internal/generated/trip/v1"
	"github.com/Argon573/template/internal/grpc/domainerror"
	"github.com/Argon573/template/internal/grpc/trip/converter"
	createuc "github.com/Argon573/template/internal/usecase/trip/position/create"
)

type usecase interface {
	Execute(ctx context.Context, params createuc.Params) (*domain.Position, error)
}

type Handler struct {
	usecase usecase
}

func New(usecase usecase) *Handler {
	return &Handler{usecase: usecase}
}

func (h *Handler) Handle(ctx context.Context, request *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	if request == nil {
		return nil, domainerror.Map(&domain.ValidationErr{Field: "request", Reason: "is required"})
	}
	tripID, err := converter.UUID("trip_id", request.GetTripId())
	if err != nil {
		return nil, domainerror.Map(err)
	}
	coordinates, err := converter.Coordinates("coordinates", request.GetCoordinates())
	if err != nil {
		return nil, domainerror.Map(err)
	}
	if err := converter.ValidateTimestamp("recorded_at", request.GetRecordedAt()); err != nil {
		return nil, domainerror.Map(err)
	}
	result, err := h.usecase.Execute(ctx, createuc.Params{
		TripID:      tripID,
		Coordinates: coordinates,
		RecordedAt:  request.GetRecordedAt().AsTime().UTC(),
	})
	if err != nil {
		return nil, domainerror.Map(err)
	}
	return converter.Position(result), nil
}
