package networksettings

import (
	"context"
)

type secretStore interface {
	Probe(context.Context) (available, locked bool, err error)
	Get(context.Context, string) (string, bool, error)
	Put(context.Context, string, string, string, string) error
	Delete(context.Context, string) error
}
