package create

import (
	"context"

	domain "github.com/Argon573/template/internal/domain/trip"
	tripv1 "github.com/Argon573/template/internal/generated/trip/v1"
	"github.com/Argon573/template/internal/grpc/domainerror"
	"github.com/Argon573/template/internal/grpc/trip/converter"
)

type usecase interface {
	Execute(ctx context.Context, params domain.CreateParams) (*domain.Trip, error)
}

type Handler struct {
	usecase usecase
}

func New(usecase usecase) *Handler {
	return &Handler{usecase: usecase}
}

func (h *Handler) Handle(ctx context.Context, request *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	params, err := converter.CreateParams(request)
	if err != nil {
		return nil, domainerror.Map(err)
	}
	result, err := h.usecase.Execute(ctx, params)
	if err != nil {
		return nil, domainerror.Map(err)
	}
	return converter.Trip(result), nil
}
