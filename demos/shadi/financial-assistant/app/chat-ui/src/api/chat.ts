/**
 * Copyright 2026 Cisco Systems, Inc. and its affiliates
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import {
  type AgentCard,
  type Message as A2AMessage,
  type Part,
  type SendMessageResult,
} from '@a2a-js/sdk'
import { AGENT_URL } from '@/config'

const TEXT_MIME_TYPE = 'text/plain'
const A2A_VERSION = '1.0'
const DEFAULT_TASK_POLL_INTERVAL_MS = 1000
const DEFAULT_TASK_TIMEOUT_MS = 240_000
const DEFAULT_REQUEST_TIMEOUT_MS = 240_000
const TASK_HISTORY_LENGTH = 0

const TASK_STATE_BY_NUMBER: Record<number, string> = {
  0: 'TASK_STATE_UNSPECIFIED',
  1: 'TASK_STATE_SUBMITTED',
  2: 'TASK_STATE_WORKING',
  3: 'TASK_STATE_COMPLETED',
  4: 'TASK_STATE_FAILED',
  5: 'TASK_STATE_CANCELED',
  6: 'TASK_STATE_INPUT_REQUIRED',
  7: 'TASK_STATE_REJECTED',
  8: 'TASK_STATE_AUTH_REQUIRED',
}

const FAILURE_STATES = new Set([
  'TASK_STATE_FAILED',
  'TASK_STATE_CANCELED',
  'TASK_STATE_REJECTED',
])

const INTERRUPTED_STATES = new Set([
  'TASK_STATE_INPUT_REQUIRED',
  'TASK_STATE_AUTH_REQUIRED',
])

export interface A2AChatResponse {
  response: string
  contextId: string
}

interface SendA2AMessageOptions {
  pollIntervalMs?: number
  timeoutMs?: number
  requestTimeoutMs?: number
  sleep?: (ms: number) => Promise<void>
  now?: () => number
}

class A2ARequestTimeoutError extends Error {
  constructor(method: string, timeoutMs: number) {
    super(`A2A ${method} request timed out after ${Math.ceil(timeoutMs / 1000)} seconds.`)
    this.name = 'A2ARequestTimeoutError'
  }
}

interface JsonRpcResponse<T> {
  result?: T
  error?: {
    code?: number
    message?: string
    data?: unknown
  }
  id?: string | number
  jsonrpc?: '2.0'
}

interface SendMessageRpcResult {
  message?: A2AResult
  task?: A2AResult
}

type A2ATaskState = string | number | undefined

type A2AResult = SendMessageResult & {
  id?: string
  contextId?: string
  status?: {
    state?: A2ATaskState
    message?: A2AMessage
  }
  artifacts?: Array<{ parts?: Part[] }>
  history?: A2AMessage[]
}

export function resolveAgentBaseUrl(
  agentUrl = AGENT_URL,
  origin = globalThis.location?.origin
) {
  const withTrailingSlash = agentUrl.endsWith('/') ? agentUrl : `${agentUrl}/`
  try {
    return new URL(withTrailingSlash).toString()
  } catch {
    if (!origin) {
      return withTrailingSlash
    }
    return new URL(withTrailingSlash, origin).toString()
  }
}

export async function getA2AAgentCard(): Promise<AgentCard> {
  const response = await fetch(new URL('.well-known/agent-card.json', resolveAgentBaseUrl()).toString(), {
    headers: {
      Accept: 'application/json',
    },
  })
  if (!response.ok) {
    throw new Error(`Agent card request failed with HTTP ${response.status}.`)
  }
  return response.json()
}

export async function sendA2AMessage(
  text: string,
  contextId?: string,
  options: SendA2AMessageOptions = {}
): Promise<A2AChatResponse> {
  const rpcResult = await postJsonRpc<SendMessageRpcResult>(
    'SendMessage',
    buildSendMessageParams(text, contextId),
    options.requestTimeoutMs
  )
  const result = unwrapA2AResult(rpcResult)
  if (!result) {
    throw new Error('Agent returned no A2A message or task.')
  }

  const task = isA2AMessage(result)
    ? result
    : await pollA2ATask(extractTaskId(result), options)
  const response = extractA2AText(task)
  if (!response) {
    throw new Error('Agent returned no text response.')
  }
  return {
    response,
    contextId: extractContextId(task) || extractContextId(result) || contextId || '',
  }
}

export function extractA2AText(result: A2AResult): string {
  if (isA2AMessage(result)) {
    return extractPartsText(result.parts)
  }

  const artifactText = result.artifacts
    ?.map((artifact) => extractPartsText(artifact.parts))
    .find(Boolean)
  if (artifactText) {
    return artifactText
  }

  if (result.status?.message) {
    return extractPartsText(result.status.message.parts)
  }

  return ''
}

async function pollA2ATask(
  taskId: string,
  options: SendA2AMessageOptions
): Promise<A2AResult> {
  const pollIntervalMs = options.pollIntervalMs ?? DEFAULT_TASK_POLL_INTERVAL_MS
  const timeoutMs = options.timeoutMs ?? DEFAULT_TASK_TIMEOUT_MS
  const requestTimeoutMs = options.requestTimeoutMs ?? DEFAULT_REQUEST_TIMEOUT_MS
  const sleep = options.sleep ?? delay
  const now = options.now ?? Date.now
  const startedAt = now()

  while (now() - startedAt <= timeoutMs) {
    let taskResult: A2AResult | SendMessageRpcResult
    try {
      taskResult = await postJsonRpc<A2AResult | SendMessageRpcResult>(
        'GetTask',
        {
          id: taskId,
          historyLength: TASK_HISTORY_LENGTH,
        },
        requestTimeoutMs
      )
    } catch (error) {
      if (error instanceof A2ARequestTimeoutError) {
        await sleep(pollIntervalMs)
        continue
      }
      throw error
    }
    const task = unwrapA2AResult(taskResult)
    if (!task) {
      throw new Error('Agent task lookup returned no task.')
    }
    const state = normalizeTaskState(task.status?.state)
    if (state === 'TASK_STATE_COMPLETED') {
      return task
    }
    if (FAILURE_STATES.has(state) || INTERRUPTED_STATES.has(state)) {
      const statusText = extractA2AText(task)
      throw new Error(statusText || `Agent task ended in state ${state}.`)
    }

    await sleep(pollIntervalMs)
  }

  throw new Error(`Agent task did not complete within ${Math.ceil(timeoutMs / 1000)} seconds.`)
}

async function postJsonRpc<T>(
  method: string,
  params: unknown,
  timeoutMs = DEFAULT_REQUEST_TIMEOUT_MS
): Promise<T> {
  const controller = new AbortController()
  const timeoutId = globalThis.setTimeout(() => controller.abort(), timeoutMs)
  let response: Response
  try {
    response = await fetch(resolveAgentBaseUrl(), {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'A2A-Version': A2A_VERSION,
        'Content-Type': 'application/json',
      },
      signal: controller.signal,
      body: JSON.stringify({
        jsonrpc: '2.0',
        id: nextMessageId(),
        method,
        params,
      }),
    })
  } catch (error) {
    if (isAbortError(error)) {
      throw new A2ARequestTimeoutError(method, timeoutMs)
    }
    throw error
  } finally {
    globalThis.clearTimeout(timeoutId)
  }
  if (!response.ok) {
    const payload = await response.json().catch(() => undefined) as JsonRpcResponse<unknown> | undefined
    if (payload?.error?.message) {
      throw new Error(payload.error.message)
    }
    throw new Error(`A2A request failed with HTTP ${response.status}.`)
  }

  const payload = (await response.json()) as JsonRpcResponse<T>
  if (payload.error) {
    throw new Error(payload.error.message || 'A2A request failed.')
  }
  if (payload.result === undefined) {
    throw new Error('A2A response did not include a result.')
  }
  return payload.result
}

function buildSendMessageParams(text: string, contextId?: string) {
  return {
    message: {
      messageId: nextMessageId(),
      ...(contextId ? { contextId } : {}),
      role: 'ROLE_USER',
      parts: [
        {
          text,
          mediaType: TEXT_MIME_TYPE,
        },
      ],
    },
    configuration: {
      acceptedOutputModes: [TEXT_MIME_TYPE],
      returnImmediately: true,
    },
  }
}

function extractContextId(result: A2AResult): string {
  if (isA2AMessage(result)) {
    return result.contextId
  }

  const task = result as SendMessageResult & {
    status?: { message?: A2AMessage }
    history?: A2AMessage[]
  }
  return (
    task.contextId ||
    task.status?.message?.contextId ||
    task.history?.[0]?.contextId ||
    ''
  )
}

function extractTaskId(result: A2AResult): string {
  if (result.id) {
    return result.id
  }
  const taskId = (result as A2AMessage).taskId
  if (taskId) {
    return taskId
  }
  throw new Error('Agent returned a task without an id.')
}

function unwrapA2AResult(result: SendMessageRpcResult | A2AResult): A2AResult | undefined {
  const wrapped = result as SendMessageRpcResult
  return wrapped.message ?? wrapped.task ?? (result as A2AResult)
}

function normalizeTaskState(state: A2ATaskState): string {
  if (typeof state === 'number') {
    return TASK_STATE_BY_NUMBER[state] ?? `TASK_STATE_${state}`
  }
  return state ?? ''
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => globalThis.setTimeout(resolve, ms))
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError'
}

function extractPartsText(parts: Part[] = []): string {
  return parts
    .map((part) => extractPartText(part))
    .filter(Boolean)
    .join('\n')
}

function extractPartText(part: Part): string {
  if (part.content?.$case === 'text') {
    return part.content.value
  }

  const protoText = (part as Part & { text?: string }).text
  return protoText ?? ''
}

function isA2AMessage(result: A2AResult): result is A2AMessage {
  return 'messageId' in result
}

function nextMessageId() {
  return globalThis.crypto?.randomUUID?.() ?? `msg-${Date.now()}-${Math.random()}`
}
