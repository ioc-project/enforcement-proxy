package main

import (
	"errors"
	"sync"
)

type configResources struct {
	client      interface{ Close() error }
	journal     interface{ Close() error }
	beforeClose func()
	once        sync.Once
	err         error
}

func (r *configResources) Close() error {
	if r == nil {
		return nil
	}
	r.once.Do(func() {
		var errs []error
		if r.beforeClose != nil {
			r.beforeClose()
		}
		if r.client != nil {
			errs = append(errs, r.client.Close())
		}
		if r.journal != nil {
			errs = append(errs, r.journal.Close())
		}
		r.err = errors.Join(errs...)
	})
	return r.err
}
