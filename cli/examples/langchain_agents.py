# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Run two scoped LangChain runnables using the same gateway."""
from langchain_core.runnables import RunnableLambda

from plain_agents import research, run, summarize

if __name__ == '__main__':
    chain = RunnableLambda(research) | RunnableLambda(summarize)
    run(chain.invoke)
