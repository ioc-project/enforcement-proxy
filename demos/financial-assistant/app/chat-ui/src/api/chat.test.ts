import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Role, type Message, type Part, type Task } from '@a2a-js/sdk'
import { extractA2AText, resolveAgentBaseUrl, sendA2AMessage } from './chat'

function textPart(value: string): Part {
  return {
    content: { $case: 'text', value },
    mediaType: 'text/plain',
    metadata: undefined,
    filename: '',
  }
}

function agentMessage(text: string, taskId = 'task-1', contextId = 'context-1'): Message {
  return {
    messageId: 'message-1',
    contextId,
    taskId,
    role: Role.ROLE_AGENT,
    parts: [textPart(text)],
    metadata: undefined,
    extensions: [],
    referenceTaskIds: [],
  }
}

function taskResult(
  state: string | number,
  text?: string,
  taskId = 'task-1',
  contextId = 'context-1'
): Task {
  return {
    id: taskId,
    contextId,
    status: {
      state,
      ...(text ? { message: agentMessage(text, taskId, contextId) } : {}),
    },
    artifacts:
      state === 'TASK_STATE_COMPLETED' || state === 3
        ? [
            {
              artifactId: 'artifact-1',
              name: 'response',
              description: '',
              parts: [textPart(text ?? 'completed task response')],
              metadata: undefined,
              extensions: [],
            },
          ]
        : [],
    history: [],
    metadata: undefined,
  } as unknown as Task
}

function rpcResponse(result: unknown): Response {
  return new Response(JSON.stringify({ jsonrpc: '2.0', id: 'rpc-1', result }), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

function requestBody(call: unknown[]) {
  const init = call[1] as RequestInit
  return JSON.parse(init.body as string)
}

describe('sendA2AMessage', () => {
  let fetchMock: ReturnType<typeof vi.fn>

  beforeEach(() => {
    fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('submits an immediate task and polls GetTask until completion', async () => {
    fetchMock
      .mockResolvedValueOnce(rpcResponse({ task: taskResult('TASK_STATE_WORKING') }))
      .mockResolvedValueOnce(rpcResponse(taskResult('TASK_STATE_WORKING')))
      .mockResolvedValueOnce(rpcResponse(taskResult('TASK_STATE_COMPLETED', 'loan approved')))

    const result = await sendA2AMessage('assess APP-7741', undefined, {
      pollIntervalMs: 0,
      sleep: async () => undefined,
    })

    expect(result).toEqual({ response: 'loan approved', contextId: 'context-1' })
    expect(fetchMock).toHaveBeenCalledTimes(3)

    const sendRequest = requestBody(fetchMock.mock.calls[0])
    expect(sendRequest.method).toBe('SendMessage')
    expect(sendRequest.params.configuration.returnImmediately).toBe(true)
    expect(sendRequest.params.message.parts[0].text).toBe('assess APP-7741')

    const pollRequest = requestBody(fetchMock.mock.calls[1])
    expect(pollRequest.method).toBe('GetTask')
    expect(pollRequest.params).toEqual({ id: 'task-1', historyLength: 0 })
  })

  it('reuses the returned context id for a follow-up and polls the new task', async () => {
    fetchMock
      .mockResolvedValueOnce(rpcResponse({ task: taskResult('TASK_STATE_WORKING') }))
      .mockResolvedValueOnce(rpcResponse(taskResult('TASK_STATE_COMPLETED', 'first response')))
      .mockResolvedValueOnce(rpcResponse({ task: taskResult('TASK_STATE_WORKING', undefined, 'task-2') }))
      .mockResolvedValueOnce(rpcResponse(taskResult('TASK_STATE_COMPLETED', 'second response', 'task-2')))

    const first = await sendA2AMessage('assess APP-7741', undefined, {
      pollIntervalMs: 0,
      sleep: async () => undefined,
    })
    const second = await sendA2AMessage('update the down payment', first.contextId, {
      pollIntervalMs: 0,
      sleep: async () => undefined,
    })

    expect(first).toEqual({ response: 'first response', contextId: 'context-1' })
    expect(second).toEqual({ response: 'second response', contextId: 'context-1' })
    expect(fetchMock).toHaveBeenCalledTimes(4)

    const secondSendRequest = requestBody(fetchMock.mock.calls[2])
    expect(secondSendRequest.method).toBe('SendMessage')
    expect(secondSendRequest.params.message.contextId).toBe('context-1')
    expect(secondSendRequest.params.message.parts[0].text).toBe('update the down payment')
    expect(secondSendRequest.params.configuration.returnImmediately).toBe(true)

    const secondPollRequest = requestBody(fetchMock.mock.calls[3])
    expect(secondPollRequest.method).toBe('GetTask')
    expect(secondPollRequest.params).toEqual({ id: 'task-2', historyLength: 0 })
  })

  it('retries a timed out GetTask poll before completing', async () => {
    fetchMock
      .mockResolvedValueOnce(rpcResponse({ task: taskResult('TASK_STATE_WORKING') }))
      .mockRejectedValueOnce(new DOMException('The operation was aborted.', 'AbortError'))
      .mockResolvedValueOnce(rpcResponse(taskResult('TASK_STATE_COMPLETED', 'recovered response')))

    await expect(
      sendA2AMessage('assess APP-7741', undefined, {
        pollIntervalMs: 0,
        requestTimeoutMs: 1,
        sleep: async () => undefined,
      })
    ).resolves.toEqual({
      response: 'recovered response',
      contextId: 'context-1',
    })

    expect(fetchMock).toHaveBeenCalledTimes(3)
    expect(requestBody(fetchMock.mock.calls[1]).method).toBe('GetTask')
    expect(requestBody(fetchMock.mock.calls[2]).method).toBe('GetTask')
  })

  it('accepts numeric completed task states from SDK-shaped responses', async () => {
    fetchMock
      .mockResolvedValueOnce(rpcResponse({ task: taskResult(2) }))
      .mockResolvedValueOnce(rpcResponse(taskResult(3, 'numeric state response')))

    await expect(
      sendA2AMessage('assess APP-7741', undefined, {
        pollIntervalMs: 0,
        sleep: async () => undefined,
      })
    ).resolves.toEqual({
      response: 'numeric state response',
      contextId: 'context-1',
    })
  })

  it.each([
    'TASK_STATE_FAILED',
    'TASK_STATE_CANCELED',
    'TASK_STATE_REJECTED',
    'TASK_STATE_INPUT_REQUIRED',
    'TASK_STATE_AUTH_REQUIRED',
  ])('surfaces terminal or interrupted task state %s', async (state) => {
    fetchMock
      .mockResolvedValueOnce(rpcResponse({ task: taskResult('TASK_STATE_WORKING') }))
      .mockResolvedValueOnce(rpcResponse(taskResult(state, `${state} details`)))

    await expect(
      sendA2AMessage('assess APP-7741', undefined, {
        pollIntervalMs: 0,
        sleep: async () => undefined,
      })
    ).rejects.toThrow(`${state} details`)
  })

  it('times out when the task never reaches a terminal state', async () => {
    let now = 0
    fetchMock.mockImplementation(async (_url: string, init: RequestInit) => {
      const body = JSON.parse(init.body as string)
      if (body.method === 'SendMessage') {
        return rpcResponse({ task: taskResult('TASK_STATE_WORKING') })
      }
      return rpcResponse(taskResult('TASK_STATE_WORKING'))
    })

    await expect(
      sendA2AMessage('assess APP-7741', undefined, {
        pollIntervalMs: 1,
        timeoutMs: 1,
        now: () => now,
        sleep: async (ms) => {
          now += ms
        },
      })
    ).rejects.toThrow('Agent task did not complete within 1 seconds.')
  })
})

describe('extractA2AText', () => {
  it('extracts text from a direct A2A message', () => {
    const result: Message = {
      messageId: 'message-1',
      contextId: 'context-1',
      taskId: '',
      role: Role.ROLE_AGENT,
      parts: [textPart('hello from message')],
      metadata: undefined,
      extensions: [],
      referenceTaskIds: [],
    }

    expect(extractA2AText(result)).toBe('hello from message')
  })

  it('extracts text from a completed task artifact', () => {
    const result: Task = {
      id: 'task-1',
      contextId: 'context-1',
      status: undefined,
      artifacts: [
        {
          artifactId: 'artifact-1',
          name: 'response',
          description: '',
          parts: [textPart('hello from artifact')],
          metadata: undefined,
          extensions: [],
        },
      ],
      history: [],
      metadata: undefined,
    }

    expect(extractA2AText(result)).toBe('hello from artifact')
  })

  it('extracts text from A2A proto JSON parts', () => {
    const result = {
      id: 'task-1',
      contextId: 'context-1',
      status: undefined,
      artifacts: [
        {
          artifactId: 'artifact-1',
          name: 'response',
          description: '',
          parts: [{ text: 'hello from proto json', mediaType: 'text/plain' }],
          metadata: undefined,
          extensions: [],
        },
      ],
      history: [],
      metadata: undefined,
    } as unknown as Task

    expect(extractA2AText(result)).toBe('hello from proto json')
  })

  it('extracts text from a task status message when artifacts are absent', () => {
    const result = {
      id: 'task-1',
      contextId: 'context-1',
      status: {
        message: {
          messageId: 'message-2',
          contextId: 'context-1',
          taskId: 'task-1',
          role: Role.ROLE_AGENT,
          parts: [textPart('hello from status')],
        },
      },
      history: [],
    } as unknown as Task

    expect(extractA2AText(result)).toBe('hello from status')
  })

  it('returns an empty string when a task has no displayable text', () => {
    const result = {
      id: 'task-1',
      contextId: 'context-1',
      status: {},
      history: [],
    } as unknown as Task

    expect(extractA2AText(result)).toBe('')
  })
})

describe('resolveAgentBaseUrl', () => {
  it('turns proxied agent paths into slash-suffixed absolute URLs for card lookup', () => {
    expect(resolveAgentBaseUrl('/agent', 'http://demo.local')).toBe(
      'http://demo.local/agent/'
    )
  })
})
