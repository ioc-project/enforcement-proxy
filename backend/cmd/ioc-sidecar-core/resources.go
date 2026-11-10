// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"sync"
)

type configResources struct {
	activation    interface{ Close() error }
	client        interface{ Close() error }
	auditDelivery interface{ Close() error }
	publisher     interface{ Close() error }
	beforeClose   func()
	once          sync.Once
	err           error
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
		if r.activation != nil {
			errs = append(errs, r.activation.Close())
		}
		if r.client != nil {
			errs = append(errs, r.client.Close())
		}
		if r.auditDelivery != nil {
			errs = append(errs, r.auditDelivery.Close())
		}
		if r.publisher != nil {
			errs = append(errs, r.publisher.Close())
		}
		r.err = errors.Join(errs...)
	})
	return r.err
}
