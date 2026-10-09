"""Runtime configuration for A2A, SLIM, and MCP transports."""

from pydantic import Field
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    """Application settings loaded from environment variables."""

    model_config = SettingsConfigDict(env_file=".env", extra="ignore")

    slim_endpoint: str = "http://localhost:46357"
    slim_namespace: str = "agntcy"
    slim_group: str = "noa-trip-planner-a2a"
    slim_shared_secret: str = Field(
        default="secretsecretsecretsecretsecretsecret", repr=False
    )
    slim_specialist_secret: str = Field(default="", repr=False)
    mcp_server_url: str = "http://localhost:8001/mcp"
    a2a_transport: str = "slimrpc"
    a2a_enforce_schedule: bool = False
    a2a_enforce_all: bool = False
    a2a_execution_directory: str = "/run/execution"
    a2a_sender_socket: str = "/run/sender/send.sock"
    a2a_schedule_socket: str = "/run/execution/worker.sock"
    oxp_api_url: str = ""
    oxp_otlp_url: str = ""
    mas_id: str = ""
    tool_transport: str = "mcp"
    agent_request_timeout_seconds: float = 120.0
