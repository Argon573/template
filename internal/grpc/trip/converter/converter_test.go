package converter

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/Argon573/template/internal/domain/trip"
	tripv1 "github.com/Argon573/template/internal/generated/trip/v1"
)

func TestTripAndTimeConversion(t *testing.T) {
	if Trip(nil) != nil {
		t.Fatal("nil trip must stay nil")
	}
	if Time(time.Time{}) != nil {
		t.Fatal("zero time must convert to nil")
	}
	if OptionalTime(nil) != nil {
		t.Fatal("nil optional time must stay nil")
	}

	now := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	finishedAt := now.Add(time.Hour)
	value := &domain.Trip{
		ID:         uuid.New(),
		UserID:     uuid.New(),
		DriverID:   uuid.New(),
		StartPoint: domain.Coordinates{Latitude: 1, Longitude: 2},
		EndPoint:   domain.Coordinates{Latitude: 3, Longitude: 4},
		Price:      100,
		Status:     domain.StatusCompleted,
		StartedAt:  now,
		FinishedAt: &finishedAt,
	}
	result := Trip(value)
	if result.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
		t.Fatalf("status: got %s", result.GetStatus())
	}
	if !result.GetStartedAt().AsTime().Equal(now) || !result.GetFinishedAt().AsTime().Equal(finishedAt) {
		t.Fatalf("times: got started=%v finished=%v", result.GetStartedAt(), result.GetFinishedAt())
	}
}

func TestProtoToDomainConversion(t *testing.T) {
	if _, err := Coordinates("point", nil); err == nil {
		t.Fatal("nil coordinates must fail")
	}
	if err := ValidateTimestamp("recorded_at", nil); err == nil {
		t.Fatal("nil timestamp must fail")
	}
	if err := ValidateTimestamp("recorded_at", timestamppb.New(time.Time{})); err == nil {
		t.Fatal("zero timestamp must fail")
	}

	userID := uuid.New()
	driverID := uuid.New()
	params, err := CreateParams(&tripv1.CreateTripRequest{
		UserId:     userID.String(),
		DriverId:   driverID.String(),
		StartPoint: &tripv1.Coordinates{Latitude: 1, Longitude: 2},
		EndPoint:   &tripv1.Coordinates{Latitude: 3, Longitude: 4},
		Price:      100,
	})
	if err != nil {
		t.Fatalf("CreateParams: %v", err)
	}
	if params.UserID != userID || params.DriverID != driverID || params.Price != 100 {
		t.Fatalf("unexpected params: %+v", params)
	}
}
