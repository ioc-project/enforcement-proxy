import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class TraceClass(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    TRACE_CLASS_UNSPECIFIED: _ClassVar[TraceClass]
    TRACE_CLASS_LLM: _ClassVar[TraceClass]
    TRACE_CLASS_TOOL_CALL: _ClassVar[TraceClass]
    TRACE_CLASS_USER_INTERACTION: _ClassVar[TraceClass]
    TRACE_CLASS_L9_INTERACTION: _ClassVar[TraceClass]

class ItemKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    ITEM_KIND_UNSPECIFIED: _ClassVar[ItemKind]
    ITEM_KIND_LLM_CALL: _ClassVar[ItemKind]
    ITEM_KIND_TOOL_CALL: _ClassVar[ItemKind]
    ITEM_KIND_USER_INTERACTION: _ClassVar[ItemKind]
    ITEM_KIND_L9_MESSAGE: _ClassVar[ItemKind]

class TransportKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    TRANSPORT_KIND_UNSPECIFIED: _ClassVar[TransportKind]
    TRANSPORT_KIND_HTTP: _ClassVar[TransportKind]
    TRANSPORT_KIND_SLIM: _ClassVar[TransportKind]

class OperatingModel(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    OPERATING_MODEL_UNSPECIFIED: _ClassVar[OperatingModel]
    OPERATING_MODEL_WHITE_BOX: _ClassVar[OperatingModel]
    OPERATING_MODEL_BLACK_BOX: _ClassVar[OperatingModel]

class OutcomeAction(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    OUTCOME_ACTION_UNSPECIFIED: _ClassVar[OutcomeAction]
    OUTCOME_ACTION_ALLOW: _ClassVar[OutcomeAction]
    OUTCOME_ACTION_BLOCK: _ClassVar[OutcomeAction]
    OUTCOME_ACTION_MODIFY: _ClassVar[OutcomeAction]
    OUTCOME_ACTION_INJECT: _ClassVar[OutcomeAction]

class UpstreamEffect(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    UPSTREAM_EFFECT_UNSPECIFIED: _ClassVar[UpstreamEffect]
    UPSTREAM_EFFECT_FORWARDED: _ClassVar[UpstreamEffect]
    UPSTREAM_EFFECT_NOT_FORWARDED: _ClassVar[UpstreamEffect]

class OutcomeSource(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    OUTCOME_SOURCE_UNSPECIFIED: _ClassVar[OutcomeSource]
    OUTCOME_SOURCE_CF_DISPOSITION: _ClassVar[OutcomeSource]
    OUTCOME_SOURCE_CONFIGURED_DEGRADATION: _ClassVar[OutcomeSource]

class IngestRejectionCode(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    INGEST_REJECTION_CODE_UNSPECIFIED: _ClassVar[IngestRejectionCode]
    INGEST_REJECTION_CODE_INVALID_ARGUMENT: _ClassVar[IngestRejectionCode]
    INGEST_REJECTION_CODE_UNSUPPORTED: _ClassVar[IngestRejectionCode]
    INGEST_REJECTION_CODE_TEMPORARY_FAILURE: _ClassVar[IngestRejectionCode]
TRACE_CLASS_UNSPECIFIED: TraceClass
TRACE_CLASS_LLM: TraceClass
TRACE_CLASS_TOOL_CALL: TraceClass
TRACE_CLASS_USER_INTERACTION: TraceClass
TRACE_CLASS_L9_INTERACTION: TraceClass
ITEM_KIND_UNSPECIFIED: ItemKind
ITEM_KIND_LLM_CALL: ItemKind
ITEM_KIND_TOOL_CALL: ItemKind
ITEM_KIND_USER_INTERACTION: ItemKind
ITEM_KIND_L9_MESSAGE: ItemKind
TRANSPORT_KIND_UNSPECIFIED: TransportKind
TRANSPORT_KIND_HTTP: TransportKind
TRANSPORT_KIND_SLIM: TransportKind
OPERATING_MODEL_UNSPECIFIED: OperatingModel
OPERATING_MODEL_WHITE_BOX: OperatingModel
OPERATING_MODEL_BLACK_BOX: OperatingModel
OUTCOME_ACTION_UNSPECIFIED: OutcomeAction
OUTCOME_ACTION_ALLOW: OutcomeAction
OUTCOME_ACTION_BLOCK: OutcomeAction
OUTCOME_ACTION_MODIFY: OutcomeAction
OUTCOME_ACTION_INJECT: OutcomeAction
UPSTREAM_EFFECT_UNSPECIFIED: UpstreamEffect
UPSTREAM_EFFECT_FORWARDED: UpstreamEffect
UPSTREAM_EFFECT_NOT_FORWARDED: UpstreamEffect
OUTCOME_SOURCE_UNSPECIFIED: OutcomeSource
OUTCOME_SOURCE_CF_DISPOSITION: OutcomeSource
OUTCOME_SOURCE_CONFIGURED_DEGRADATION: OutcomeSource
INGEST_REJECTION_CODE_UNSPECIFIED: IngestRejectionCode
INGEST_REJECTION_CODE_INVALID_ARGUMENT: IngestRejectionCode
INGEST_REJECTION_CODE_UNSUPPORTED: IngestRejectionCode
INGEST_REJECTION_CODE_TEMPORARY_FAILURE: IngestRejectionCode

class GetInfoRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class TraceItem(_message.Message):
    __slots__ = ("trace_item_id", "trace_context", "observed_at", "trace_class", "item_kind", "source", "destination", "transport", "episode_urn", "operating_model", "mediation_item_id", "applied_outcome")
    TRACE_ITEM_ID_FIELD_NUMBER: _ClassVar[int]
    TRACE_CONTEXT_FIELD_NUMBER: _ClassVar[int]
    OBSERVED_AT_FIELD_NUMBER: _ClassVar[int]
    TRACE_CLASS_FIELD_NUMBER: _ClassVar[int]
    ITEM_KIND_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    DESTINATION_FIELD_NUMBER: _ClassVar[int]
    TRANSPORT_FIELD_NUMBER: _ClassVar[int]
    EPISODE_URN_FIELD_NUMBER: _ClassVar[int]
    OPERATING_MODEL_FIELD_NUMBER: _ClassVar[int]
    MEDIATION_ITEM_ID_FIELD_NUMBER: _ClassVar[int]
    APPLIED_OUTCOME_FIELD_NUMBER: _ClassVar[int]
    trace_item_id: str
    trace_context: TraceContext
    observed_at: _timestamp_pb2.Timestamp
    trace_class: TraceClass
    item_kind: ItemKind
    source: EndpointRef
    destination: EndpointRef
    transport: TransportContext
    episode_urn: str
    operating_model: OperatingModel
    mediation_item_id: str
    applied_outcome: AppliedOutcome
    def __init__(self, trace_item_id: _Optional[str] = ..., trace_context: _Optional[_Union[TraceContext, _Mapping]] = ..., observed_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., trace_class: _Optional[_Union[TraceClass, str]] = ..., item_kind: _Optional[_Union[ItemKind, str]] = ..., source: _Optional[_Union[EndpointRef, _Mapping]] = ..., destination: _Optional[_Union[EndpointRef, _Mapping]] = ..., transport: _Optional[_Union[TransportContext, _Mapping]] = ..., episode_urn: _Optional[str] = ..., operating_model: _Optional[_Union[OperatingModel, str]] = ..., mediation_item_id: _Optional[str] = ..., applied_outcome: _Optional[_Union[AppliedOutcome, _Mapping]] = ...) -> None: ...

class TraceContext(_message.Message):
    __slots__ = ("trace_id", "span_id", "parent_span_id", "sampled")
    TRACE_ID_FIELD_NUMBER: _ClassVar[int]
    SPAN_ID_FIELD_NUMBER: _ClassVar[int]
    PARENT_SPAN_ID_FIELD_NUMBER: _ClassVar[int]
    SAMPLED_FIELD_NUMBER: _ClassVar[int]
    trace_id: str
    span_id: str
    parent_span_id: str
    sampled: bool
    def __init__(self, trace_id: _Optional[str] = ..., span_id: _Optional[str] = ..., parent_span_id: _Optional[str] = ..., sampled: _Optional[bool] = ...) -> None: ...

class EndpointRef(_message.Message):
    __slots__ = ("reference",)
    REFERENCE_FIELD_NUMBER: _ClassVar[int]
    reference: str
    def __init__(self, reference: _Optional[str] = ...) -> None: ...

class TransportContext(_message.Message):
    __slots__ = ("kind", "protocol", "route")
    KIND_FIELD_NUMBER: _ClassVar[int]
    PROTOCOL_FIELD_NUMBER: _ClassVar[int]
    ROUTE_FIELD_NUMBER: _ClassVar[int]
    kind: TransportKind
    protocol: str
    route: str
    def __init__(self, kind: _Optional[_Union[TransportKind, str]] = ..., protocol: _Optional[str] = ..., route: _Optional[str] = ...) -> None: ...

class AppliedOutcome(_message.Message):
    __slots__ = ("action", "upstream_effect", "reason_code", "source")
    ACTION_FIELD_NUMBER: _ClassVar[int]
    UPSTREAM_EFFECT_FIELD_NUMBER: _ClassVar[int]
    REASON_CODE_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    action: OutcomeAction
    upstream_effect: UpstreamEffect
    reason_code: str
    source: OutcomeSource
    def __init__(self, action: _Optional[_Union[OutcomeAction, str]] = ..., upstream_effect: _Optional[_Union[UpstreamEffect, str]] = ..., reason_code: _Optional[str] = ..., source: _Optional[_Union[OutcomeSource, str]] = ...) -> None: ...

class IngestAck(_message.Message):
    __slots__ = ("accepted_trace_item_ids", "rejected")
    ACCEPTED_TRACE_ITEM_IDS_FIELD_NUMBER: _ClassVar[int]
    REJECTED_FIELD_NUMBER: _ClassVar[int]
    accepted_trace_item_ids: _containers.RepeatedScalarFieldContainer[str]
    rejected: _containers.RepeatedCompositeFieldContainer[IngestRejection]
    def __init__(self, accepted_trace_item_ids: _Optional[_Iterable[str]] = ..., rejected: _Optional[_Iterable[_Union[IngestRejection, _Mapping]]] = ...) -> None: ...

class IngestRejection(_message.Message):
    __slots__ = ("trace_item_id", "code")
    TRACE_ITEM_ID_FIELD_NUMBER: _ClassVar[int]
    CODE_FIELD_NUMBER: _ClassVar[int]
    trace_item_id: str
    code: IngestRejectionCode
    def __init__(self, trace_item_id: _Optional[str] = ..., code: _Optional[_Union[IngestRejectionCode, str]] = ...) -> None: ...

class IngestCapabilities(_message.Message):
    __slots__ = ("accepted_trace_classes", "accepted_item_kinds", "max_items_per_stream")
    ACCEPTED_TRACE_CLASSES_FIELD_NUMBER: _ClassVar[int]
    ACCEPTED_ITEM_KINDS_FIELD_NUMBER: _ClassVar[int]
    MAX_ITEMS_PER_STREAM_FIELD_NUMBER: _ClassVar[int]
    accepted_trace_classes: _containers.RepeatedScalarFieldContainer[TraceClass]
    accepted_item_kinds: _containers.RepeatedScalarFieldContainer[ItemKind]
    max_items_per_stream: int
    def __init__(self, accepted_trace_classes: _Optional[_Iterable[_Union[TraceClass, str]]] = ..., accepted_item_kinds: _Optional[_Iterable[_Union[ItemKind, str]]] = ..., max_items_per_stream: _Optional[int] = ...) -> None: ...
