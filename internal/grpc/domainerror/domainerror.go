package domainerror

import (
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/Argon573/template/internal/domain/trip"
)

func Map(err error) error {
	var validationErr *domain.ValidationErr
	if errors.As(err, &validationErr) {
		return status.Error(codes.InvalidArgument, validationErr.Error())
	}

	switch {
	case errors.Is(err, domain.ErrTripNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, domain.ErrTripCompleted), errors.Is(err, domain.ErrTripCannotBeFinished):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, domain.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, err.Error())
	default:
		return status.Error(codes.Internal, "internal server error")
	}
}
