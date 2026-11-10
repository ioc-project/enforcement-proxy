// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package host

import (
	"errors"
	"sync"
)

type Resources struct {
	Activation    interface{ Close() error }
	Client        interface{ Close() error }
	AuditDelivery interface{ Close() error }
	Publisher     interface{ Close() error }
	BeforeClose   func()
	once          sync.Once
	err           error
}

func (r *Resources) Close() error {
	if r == nil {
		return nil
	}
	r.once.Do(func() {
		var errs []error
		if r.BeforeClose != nil {
			r.BeforeClose()
		}
		if r.Activation != nil {
			errs = append(errs, r.Activation.Close())
		}
		if r.Client != nil {
			errs = append(errs, r.Client.Close())
		}
		if r.AuditDelivery != nil {
			errs = append(errs, r.AuditDelivery.Close())
		}
		if r.Publisher != nil {
			errs = append(errs, r.Publisher.Close())
		}
		r.err = errors.Join(errs...)
	})
	return r.err
}
