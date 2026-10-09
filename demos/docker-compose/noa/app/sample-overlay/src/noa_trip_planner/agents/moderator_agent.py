"""Retain upstream orchestration; inject only the demo's protected LLM client."""
from noa_trip_planner.upstream_moderator import ModeratorAgent as UpstreamModerator
from noa_trip_planner.http_enforcement import make_llm


class ModeratorAgent(UpstreamModerator):
    def __init__(self, system_prompt, tools=(), llm=None, max_tool_iterations=8):
        super().__init__(system_prompt, tools, llm or make_llm("moderator"), max_tool_iterations)
