package trip

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/Argon573/template/internal/domain/trip"
	tripv1 "github.com/Argon573/template/internal/generated/trip/v1"
	"github.com/Argon573/template/internal/grpc/trip/addposition"
	"github.com/Argon573/template/internal/grpc/trip/create"
	"github.com/Argon573/template/internal/grpc/trip/finish"
	"github.com/Argon573/template/internal/grpc/trip/get"
	"github.com/Argon573/template/internal/grpc/trip/listpositions"
	positioncreate "github.com/Argon573/template/internal/usecase/trip/position/create"
)

type createStub struct {
	value *domain.Trip
	err   error
}

func (s *createStub) Execute(context.Context, domain.CreateParams) (*domain.Trip, error) {
	return s.value, s.err
}

type getStub struct {
	value *domain.Trip
	err   error
}

func (s *getStub) Execute(context.Context, uuid.UUID) (*domain.Trip, error) {
	return s.value, s.err
}

type positionCreateStub struct {
	value *domain.Position
	err   error
}

func (s *positionCreateStub) Execute(context.Context, positioncreate.Params) (*domain.Position, error) {
	return s.value, s.err
}

type positionListStub struct {
	value []domain.Position
	err   error
}

func (s *positionListStub) Execute(context.Context, uuid.UUID) ([]domain.Position, error) {
	return s.value, s.err
}

func TestServiceMethods(t *testing.T) {
	id := uuid.New()
	now := time.Now().UTC()
	value := &domain.Trip{
		ID:         id,
		UserID:     uuid.New(),
		DriverID:   uuid.New(),
		StartPoint: domain.Coordinates{Latitude: 1, Longitude: 2},
		EndPoint:   domain.Coordinates{Latitude: 3, Longitude: 4},
		Status:     domain.StatusActive,
		StartedAt:  now,
	}
	position := &domain.Position{
		ID:          1,
		TripID:      id,
		Coordinates: domain.Coordinates{Latitude: 5, Longitude: 6},
		RecordedAt:  now,
	}
	createUsecase := &createStub{value: value}
	getUsecase := &getStub{value: value}
	finishUsecase := &getStub{value: value}
	positionCreateUsecase := &positionCreateStub{value: position}
	positionListUsecase := &positionListStub{value: []domain.Position{*position}}
	service := New(
		create.New(createUsecase),
		get.New(getUsecase),
		finish.New(finishUsecase),
		addposition.New(positionCreateUsecase),
		listpositions.New(positionListUsecase),
	)
	ctx := context.Background()

	createRequest := &tripv1.CreateTripRequest{
		UserId:     value.UserID.String(),
		DriverId:   value.DriverID.String(),
		StartPoint: &tripv1.Coordinates{Latitude: 1, Longitude: 2},
		EndPoint:   &tripv1.Coordinates{Latitude: 3, Longitude: 4},
	}
	if response, err := service.CreateTrip(ctx, createRequest); err != nil || response.GetId() != id.String() {
		t.Fatalf("CreateTrip: response=%v err=%v", response, err)
	}
	createUsecase.err = domain.ErrDriverBusy
	if _, err := service.CreateTrip(ctx, createRequest); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("CreateTrip code: got %s", status.Code(err))
	}
	createUsecase.err = nil
	if _, err := service.CreateTrip(ctx, &tripv1.CreateTripRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("CreateTrip validation code: got %s", status.Code(err))
	}

	if response, err := service.GetTrip(ctx, &tripv1.GetTripRequest{TripId: id.String()}); err != nil || response.GetId() != id.String() {
		t.Fatalf("GetTrip: response=%v err=%v", response, err)
	}
	getUsecase.err = domain.ErrTripNotFound
	if _, err := service.GetTrip(ctx, &tripv1.GetTripRequest{TripId: id.String()}); status.Code(err) != codes.NotFound {
		t.Fatalf("GetTrip code: got %s", status.Code(err))
	}
	getUsecase.err = errors.New("database")
	if _, err := service.GetTrip(ctx, &tripv1.GetTripRequest{TripId: id.String()}); status.Code(err) != codes.Internal {
		t.Fatalf("GetTrip internal code: got %s", status.Code(err))
	}

	if response, err := service.FinishTrip(ctx, &tripv1.FinishTripRequest{TripId: id.String()}); err != nil || response.GetId() != id.String() {
		t.Fatalf("FinishTrip: response=%v err=%v", response, err)
	}
	finishUsecase.err = domain.ErrTripCompleted
	if _, err := service.FinishTrip(ctx, &tripv1.FinishTripRequest{TripId: id.String()}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("FinishTrip code: got %s", status.Code(err))
	}

	addRequest := &tripv1.AddPositionRequest{
		TripId:      id.String(),
		Coordinates: &tripv1.Coordinates{Latitude: 5, Longitude: 6},
		RecordedAt:  timestamppb.New(now),
	}
	if response, err := service.AddPosition(ctx, addRequest); err != nil || response.GetId() != position.ID {
		t.Fatalf("AddPosition: response=%v err=%v", response, err)
	}
	positionCreateUsecase.err = domain.ErrTripCompleted
	if _, err := service.AddPosition(ctx, addRequest); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("AddPosition code: got %s", status.Code(err))
	}

	listRequest := &tripv1.ListPositionsRequest{TripId: id.String()}
	if response, err := service.ListPositions(ctx, listRequest); err != nil || len(response.GetPositions()) != 1 {
		t.Fatalf("ListPositions: response=%v err=%v", response, err)
	}
	positionListUsecase.err = domain.ErrTripNotFound
	if _, err := service.ListPositions(ctx, listRequest); status.Code(err) != codes.NotFound {
		t.Fatalf("ListPositions code: got %s", status.Code(err))
	}
}
