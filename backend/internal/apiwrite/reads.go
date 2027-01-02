package apiwrite

import (
	"context"
	"errors"

	"app/internal/sqltext"
)

// The context decides where a query of app/models runs: with the context of a Unit in the transaction of the unit, and otherwise on
// the pool of WithReads.

type unitKey struct{}

type readsKey struct{}

// UnitOf is the unit of work that a model write belongs to.
func UnitOf(ctx context.Context) (*Unit, error) {
	u, _ := ctx.Value(unitKey{}).(*Unit)
	if u == nil || u.Tx == nil {
		return nil, errors.New("a model can only be written with the context of an open unit of work")
	}
	return u, nil
}

// WithReads lets the queries of app/models use ctx. They run on reads.
func WithReads(ctx context.Context, reads *sqltext.DB) context.Context {
	return context.WithValue(ctx, readsKey{}, reads)
}

// Reader is the connection for a query of app/models.
func Reader(ctx context.Context) (Querier, error) {
	if _, inUnit := ctx.Value(unitKey{}).(*Unit); inUnit {
		u, err := UnitOf(ctx)
		if err != nil {
			return nil, err
		}
		return u.Tx, nil
	}
	if reads, _ := ctx.Value(readsKey{}).(*sqltext.DB); reads != nil {
		return reads, nil
	}
	return nil, errors.New("the context has no database for the models")
}
