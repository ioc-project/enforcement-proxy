package request

import "context"

type Repository interface {
	Create(context.Context, Record) error
	Update(context.Context, Record) error
	Get(context.Context, string) (Record, error)
	List(context.Context, Query) (Page, error)
	Filters(context.Context) (Filters, error)
}
