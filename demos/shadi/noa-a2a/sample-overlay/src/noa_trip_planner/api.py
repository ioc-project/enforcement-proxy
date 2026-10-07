import os
from contextlib import asynccontextmanager
from importlib.metadata import version

import uvicorn
from dotenv import load_dotenv
from fastapi import FastAPI, HTTPException, Request
from pydantic import BaseModel

from noa_trip_planner.application_runtime import ApplicationRuntime
from noa_trip_planner.multi_agent_system import ask_question
from noa_trip_planner.settings import Settings
from noa_trip_planner.agents.delegation_tools import AgentDelegationToolset
from noa_trip_planner.enforcement import ContextUnavailable
from noa_trip_planner.a2a.host_ipc import AuthorizationDenied


load_dotenv()  # Load environment variables from .env file


def create_app(runtime: ApplicationRuntime | None = None) -> FastAPI:
    application_runtime = runtime or ApplicationRuntime(Settings())

    @asynccontextmanager
    async def lifespan(app: FastAPI):
        await application_runtime.start()
        app.state.runtime = application_runtime
        try:
            yield
        finally:
            await application_runtime.stop()

    application = FastAPI(title="NOA Trip Planner A2A API", lifespan=lifespan)

    @application.get("/")
    def root():
        return {"message": "NOA Trip Planner A2A API"}

    @application.get("/health")
    def health():
        return {"status": "healthy"}

    @application.get("/ready")
    def ready(request: Request):
        current_runtime: ApplicationRuntime = request.app.state.runtime
        if not current_runtime.ready:
            raise HTTPException(status_code=503, detail="Runtime is not ready")
        return {"status": "ready"}

    @application.get("/version")
    def get_pkg_version():
        return {"version": version("noa-trip-planner-a2a")}

    @application.get("/stats")
    def stats():
        return {"schedule_agent_executions": application_runtime.schedule_executions}

    if os.getenv("NOA_QUALIFICATION_ENABLED") == "true":
        @application.post("/qualification/ask")
        async def qualification_ask(payload: AskRequest):
            # Deterministic moderator tool selection; same real tool/messenger/peer.
            tools = AgentDelegationToolset(application_runtime.require_messenger(), ("schedule_agent",))
            try:
                result = await tools.tools[0].ainvoke({"query": payload.question})
                return {"outcome": "ALLOWED", "result": result}
            except ContextUnavailable as error:
                raise HTTPException(503, detail=str(error)) from error
            except RuntimeError as error:
                status = 403 if isinstance(error, AuthorizationDenied) else 503
                raise HTTPException(status, detail=str(error)) from error

    @application.post("/ask")
    async def ask(payload: AskRequest, request: Request):
        current_runtime: ApplicationRuntime = request.app.state.runtime
        if not current_runtime.ready:
            raise HTTPException(status_code=503, detail="Runtime is not ready")
        return await ask_question(
            payload.question,
            current_runtime.require_messenger(),
            payload.thread_id,
            payload.debugging,
        )

    return application


class AskRequest(BaseModel):
    question: str
    thread_id: str = "default"
    debugging: bool = True


app = create_app()


def main():
    port = int(os.environ.get("NOA_API_PORT", 8000))
    host = os.environ.get("NOA_API_HOST", "0.0.0.0")
    uvicorn.run(app, host=host, port=port, timeout_keep_alive=3600)


if __name__ == "__main__":
    main()
