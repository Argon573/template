package trip

import (
	"context"

	tripv1 "github.com/Argon573/template/internal/generated/trip/v1"
	"github.com/Argon573/template/internal/grpc/trip/addposition"
	"github.com/Argon573/template/internal/grpc/trip/create"
	"github.com/Argon573/template/internal/grpc/trip/finish"
	"github.com/Argon573/template/internal/grpc/trip/get"
	"github.com/Argon573/template/internal/grpc/trip/listpositions"
)

type Service struct {
	tripv1.UnimplementedTripServiceServer
	create        *create.Handler
	get           *get.Handler
	finish        *finish.Handler
	addPosition   *addposition.Handler
	listPositions *listpositions.Handler
}

func New(
	createHandler *create.Handler,
	getHandler *get.Handler,
	finishHandler *finish.Handler,
	addPositionHandler *addposition.Handler,
	listPositionsHandler *listpositions.Handler,
) *Service {
	return &Service{
		create:        createHandler,
		get:           getHandler,
		finish:        finishHandler,
		addPosition:   addPositionHandler,
		listPositions: listPositionsHandler,
	}
}

func (s *Service) CreateTrip(ctx context.Context, request *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return s.create.Handle(ctx, request)
}

func (s *Service) GetTrip(ctx context.Context, request *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return s.get.Handle(ctx, request)
}

func (s *Service) FinishTrip(ctx context.Context, request *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return s.finish.Handle(ctx, request)
}

func (s *Service) AddPosition(ctx context.Context, request *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return s.addPosition.Handle(ctx, request)
}

func (s *Service) ListPositions(ctx context.Context, request *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return s.listPositions.Handle(ctx, request)
}
