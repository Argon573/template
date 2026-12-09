package converter

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/Argon573/template/internal/domain/trip"
	tripv1 "github.com/Argon573/template/internal/generated/trip/v1"
)

const requiredReason = "is required"

func UUID(field, value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &domain.ValidationErr{Field: field, Reason: "must be a non-empty UUID"}
	}
	return id, nil
}

func Coordinates(field string, value *tripv1.Coordinates) (domain.Coordinates, error) {
	if value == nil {
		return domain.Coordinates{}, &domain.ValidationErr{Field: field, Reason: requiredReason}
	}
	coordinates, err := domain.NewCoordinates(value.GetLatitude(), value.GetLongitude())
	if err != nil {
		return domain.Coordinates{}, &domain.ValidationErr{Field: field, Reason: err.Error()}
	}
	return *coordinates, nil
}

func ValidateTimestamp(field string, value *timestamppb.Timestamp) error {
	if value == nil {
		return &domain.ValidationErr{Field: field, Reason: requiredReason}
	}
	if err := value.CheckValid(); err != nil {
		return &domain.ValidationErr{Field: field, Reason: err.Error()}
	}
	if value.AsTime().IsZero() {
		return &domain.ValidationErr{Field: field, Reason: requiredReason}
	}
	return nil
}

func Time(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}
	return timestamppb.New(value.UTC())
}

func OptionalTime(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}
	return Time(*value)
}

func CreateParams(request *tripv1.CreateTripRequest) (domain.CreateParams, error) {
	if request == nil {
		return domain.CreateParams{}, &domain.ValidationErr{Field: "request", Reason: requiredReason}
	}
	userID, err := UUID("user_id", request.GetUserId())
	if err != nil {
		return domain.CreateParams{}, err
	}
	driverID, err := UUID("driver_id", request.GetDriverId())
	if err != nil {
		return domain.CreateParams{}, err
	}
	startPoint, err := Coordinates("start_point", request.GetStartPoint())
	if err != nil {
		return domain.CreateParams{}, err
	}
	endPoint, err := Coordinates("end_point", request.GetEndPoint())
	if err != nil {
		return domain.CreateParams{}, err
	}
	if request.GetPrice() < 0 {
		return domain.CreateParams{}, &domain.ValidationErr{Field: "price", Reason: "cannot be negative"}
	}
	return domain.CreateParams{
		UserID:     userID,
		DriverID:   driverID,
		StartPoint: startPoint,
		EndPoint:   endPoint,
		Price:      request.GetPrice(),
	}, nil
}

func Trip(value *domain.Trip) *tripv1.Trip {
	if value == nil {
		return nil
	}
	status := tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch value.Status {
	case domain.StatusActive:
		status = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case domain.StatusCompleted:
		status = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &tripv1.Trip{
		Id:       value.ID.String(),
		UserId:   value.UserID.String(),
		DriverId: value.DriverID.String(),
		StartPoint: &tripv1.Coordinates{
			Latitude:  value.StartPoint.Latitude,
			Longitude: value.StartPoint.Longitude,
		},
		EndPoint: &tripv1.Coordinates{
			Latitude:  value.EndPoint.Latitude,
			Longitude: value.EndPoint.Longitude,
		},
		Price:          value.Price,
		Status:         status,
		StartedAt:      Time(value.StartedAt),
		FinishedAt:     OptionalTime(value.FinishedAt),
		LastPositionAt: OptionalTime(value.LastPositionAt),
	}
}

func Position(value *domain.Position) *tripv1.Position {
	if value == nil {
		return nil
	}
	return &tripv1.Position{
		Id:     value.ID,
		TripId: value.TripID.String(),
		Coordinates: &tripv1.Coordinates{
			Latitude:  value.Coordinates.Latitude,
			Longitude: value.Coordinates.Longitude,
		},
		RecordedAt: Time(value.RecordedAt),
	}
}

func Positions(values []domain.Position) []*tripv1.Position {
	result := make([]*tripv1.Position, 0, len(values))
	for i := range values {
		result = append(result, Position(&values[i]))
	}
	return result
}

func ValidateRange(from, to *timestamppb.Timestamp, limit int32) error {
	if limit < 0 {
		return &domain.ValidationErr{Field: "limit", Reason: "cannot be negative"}
	}
	var fromTime time.Time
	if from != nil {
		if err := from.CheckValid(); err != nil {
			return &domain.ValidationErr{Field: "from", Reason: err.Error()}
		}
		fromTime = from.AsTime()
	}
	if to != nil {
		if err := to.CheckValid(); err != nil {
			return &domain.ValidationErr{Field: "to", Reason: err.Error()}
		}
		if !fromTime.IsZero() && to.AsTime().Before(fromTime) {
			return &domain.ValidationErr{Field: "to", Reason: fmt.Sprintf("must not be before %s", fromTime.UTC().Format(time.RFC3339))}
		}
	}
	return nil
}
