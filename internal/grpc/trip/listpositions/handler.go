package listpositions

import (
	"context"

	"github.com/google/uuid"

	domain "github.com/Argon573/template/internal/domain/trip"
	tripv1 "github.com/Argon573/template/internal/generated/trip/v1"
	"github.com/Argon573/template/internal/grpc/domainerror"
	"github.com/Argon573/template/internal/grpc/trip/converter"
)

type usecase interface {
	Execute(ctx context.Context, tripID uuid.UUID) ([]domain.Position, error)
}

type Handler struct {
	usecase usecase
}

func New(usecase usecase) *Handler {
	return &Handler{usecase: usecase}
}

func (h *Handler) Handle(ctx context.Context, request *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	if request == nil {
		return nil, domainerror.Map(&domain.ValidationErr{Field: "request", Reason: "is required"})
	}
	tripID, err := converter.UUID("trip_id", request.GetTripId())
	if err != nil {
		return nil, domainerror.Map(err)
	}
	if err := converter.ValidateRange(request.GetFrom(), request.GetTo(), request.GetLimit()); err != nil {
		return nil, domainerror.Map(err)
	}
	result, err := h.usecase.Execute(ctx, tripID)
	if err != nil {
		return nil, domainerror.Map(err)
	}
	if request.GetFrom() != nil || request.GetTo() != nil || request.GetLimit() > 0 {
		result = filter(result, request)
	}
	return &tripv1.ListPositionsResponse{Positions: converter.Positions(result)}, nil
}

func filter(values []domain.Position, request *tripv1.ListPositionsRequest) []domain.Position {
	result := make([]domain.Position, 0, len(values))
	for _, value := range values {
		if request.GetFrom() != nil && value.RecordedAt.Before(request.GetFrom().AsTime()) {
			continue
		}
		if request.GetTo() != nil && value.RecordedAt.After(request.GetTo().AsTime()) {
			continue
		}
		result = append(result, value)
		if request.GetLimit() > 0 && len(result) >= int(request.GetLimit()) {
			break
		}
	}
	return result
}
