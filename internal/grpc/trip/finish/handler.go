package finish

import (
	"context"

	"github.com/google/uuid"

	domain "github.com/Argon573/template/internal/domain/trip"
	tripv1 "github.com/Argon573/template/internal/generated/trip/v1"
	"github.com/Argon573/template/internal/grpc/domainerror"
	"github.com/Argon573/template/internal/grpc/trip/converter"
)

type usecase interface {
	Execute(ctx context.Context, id uuid.UUID) (*domain.Trip, error)
}

type Handler struct {
	usecase usecase
}

func New(usecase usecase) *Handler {
	return &Handler{usecase: usecase}
}

func (h *Handler) Handle(ctx context.Context, request *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	if request == nil {
		return nil, domainerror.Map(&domain.ValidationErr{Field: "request", Reason: "is required"})
	}
	id, err := converter.UUID("trip_id", request.GetTripId())
	if err != nil {
		return nil, domainerror.Map(err)
	}
	result, err := h.usecase.Execute(ctx, id)
	if err != nil {
		return nil, domainerror.Map(err)
	}
	return converter.Trip(result), nil
}
