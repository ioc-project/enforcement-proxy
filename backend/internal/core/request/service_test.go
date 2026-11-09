// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package request

import (
	"context"
	"reflect"
	"testing"
	"time"
)

type writer struct{ record Record }

func (w *writer) Create(_ context.Context, record Record) error {
	w.record = record
	return nil
}

func TestAuditServiceRecordsMetadataWithoutSubmittedContent(t *testing.T) {
	w := &writer{}
	now := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	record, err := (AuditService{Store: w, Now: func() time.Time { return now }}).Record(context.Background(), AuditInput{
		TraceID: "trace", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination",
		ReturnedDisposition: ActionAllow, AppliedOutcome: OutcomeAllowed,
	})
	if err != nil {
		t.Fatal(err)
	}
	if record.ID == "" || record.RecordedAt != now || !reflect.DeepEqual(record.SubmittedForm, CapturedForm{}) {
		t.Fatalf("record=%#v", record)
	}
	if !reflect.DeepEqual(w.record, record) {
		t.Fatalf("stored=%#v want=%#v", w.record, record)
	}
}
