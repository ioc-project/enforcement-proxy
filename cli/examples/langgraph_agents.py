# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Run two scoped LangGraph nodes using the same gateway."""
from typing import TypedDict

from langgraph.graph import END, START, StateGraph

from plain_agents import research, run, summarize


class State(TypedDict):
    text: str


def workflow(question):
    graph = StateGraph(State)
    graph.add_node('research', lambda state: {'text': research(state['text'])})
    graph.add_node('summarize', lambda state: {'text': summarize(state['text'])})
    graph.add_edge(START, 'research')
    graph.add_edge('research', 'summarize')
    graph.add_edge('summarize', END)
    return graph.compile().invoke({'text': question})['text']


if __name__ == '__main__':
    run(workflow)
