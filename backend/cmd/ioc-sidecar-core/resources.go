package main

import (
	"errors"
	"sync"
)

type configResources struct {
	client   interface{ Close() error }
	database interface{ Disconnect() error }
	once     sync.Once
	err      error
}

func (r *configResources) Close() error {
	if r == nil {
		return nil
	}
	r.once.Do(func() {
		var errs []error
		if r.client != nil {
			errs = append(errs, r.client.Close())
		}
		if r.database != nil {
			errs = append(errs, r.database.Disconnect())
		}
		r.err = errors.Join(errs...)
	})
	return r.err
}
