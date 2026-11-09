// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

// An ID alone is insufficient to associate supervisor evidence with a decision.
// Keep every request context and workload/activity field exact; no response can
// promote authorization into execution or provide a second CF disposition.
const middlewareLinkSQL = `
 a.middleware_authorization IS NOT NULL
 AND audit_records.middleware_response_observation ->> 'authorization_record_id' = a.id
 AND audit_records.mas_id = a.mas_id
 AND audit_records.source_agent_id = a.source_agent_id
 AND audit_records.destination_agent_id = a.destination_agent_id
 AND audit_records.trace_id = a.trace_id AND audit_records.span_id = a.span_id
 AND audit_records.protocol = a.protocol AND audit_records.route = a.route
 AND audit_records.item_kind = a.item_kind AND audit_records.operating_model = a.operating_model
 AND audit_records.middleware_response_observation -> 'context' = a.middleware_authorization -> 'context'`
