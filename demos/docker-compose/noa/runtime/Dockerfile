# syntax=docker/dockerfile:1.7
# The SHADi demo runtime on top of the published NOA image (the build context is this directory).
# The application itself is not built here: MAS_IMAGE is the image the oxp-sample-apps workflow publishes.
ARG MAS_IMAGE
FROM ${MAS_IMAGE} AS openshell
COPY --chown=user:user noa_demo/execution.py noa_demo/openshell.py /demo-runtime/noa_demo/
ENV PYTHONPATH=/demo-runtime
CMD ["/app/bin/python", "-m", "noa_demo.openshell"]

FROM ${MAS_IMAGE} AS shadi
COPY --chown=user:user . /demo-runtime
ENV PYTHONPATH=/demo-runtime
CMD ["/app/bin/python", "-m", "noa_demo.shadi"]

FROM shadi AS test-shadi
RUN /app/bin/python -m unittest discover -s /demo-runtime/tests -v
