package request

import (
	"context"
	"errors"
)

var (
	ErrNotFound      = errors.New("audit record not found")
	ErrAlreadyExists = errors.New("audit record already exists")
)

type Writer interface {
	Create(context.Context, Record) error
}

type Reader interface {
	Get(context.Context, string) (Record, error)
	List(context.Context, Query) (Page, error)
	Filters(context.Context) (Filters, error)
}

type Repository interface {
	Writer
	Reader
}
