#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Publish docs/*.md pages to a Confluence Cloud space.

The script is intentionally dependency-free so the GitHub Action can run on a
plain hosted runner. It converts the Markdown patterns this repo uses into
Confluence's storage XHTML and then creates or updates pages by title.
"""

from __future__ import annotations

import argparse
import base64
import dataclasses
import fnmatch
import hashlib
import html
import json
import posixpath
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any


REPO_ROOT = Path(__file__).resolve().parents[2]


@dataclasses.dataclass(frozen=True)
class SpaceTarget:
    api_base: str
    rest_base: str
    web_space_url: str
    key: str


@dataclasses.dataclass
class DocPage:
    path: Path
    rel: Path
    title: str
    parent_rel: Path | None
    storage: str = ""
    sha256: str = ""


def parse_space_url(value: str) -> SpaceTarget:
    parsed = urllib.parse.urlparse(value.strip().rstrip("/"))
    if not parsed.scheme or not parsed.netloc:
        raise ValueError("CONFLUENCE_SPACE_URL must be an absolute URL")

    parts = [part for part in parsed.path.split("/") if part]
    try:
        space_index = parts.index("spaces")
        space_key = parts[space_index + 1]
    except (ValueError, IndexError) as exc:
        raise ValueError(
            "CONFLUENCE_SPACE_URL must look like "
            "https://example.atlassian.net/wiki/spaces/SPACEKEY"
        ) from exc

    base_parts = parts[:space_index]
    if not base_parts or base_parts[-1] != "wiki":
        base_parts.append("wiki")
    wiki_base = urllib.parse.urlunparse(
        (parsed.scheme, parsed.netloc, "/" + "/".join(base_parts), "", "", "")
    ).rstrip("/")
    return SpaceTarget(
        api_base=f"{wiki_base}/api/v2",
        rest_base=f"{wiki_base}/rest/api",
        web_space_url=f"{wiki_base}/spaces/{space_key}",
        key=space_key,
    )


def authorization_header(api_key: str) -> str:
    token = api_key.strip()
    if not token:
        raise ValueError("CONFLUENCE_API_KEY is empty")
    if re.match(r"^(basic|bearer)\s+", token, flags=re.IGNORECASE):
        return token
    if ":" in token:
        return basic_auth_header(token.encode("utf-8"))
    decoded = maybe_base64_decode(token)
    if decoded and b":" in decoded:
        return basic_auth_header(decoded)
    return f"Bearer {token}"


def basic_auth_header(value: bytes) -> str:
    encoded = base64.b64encode(value).decode("ascii")
    return f"Basic {encoded}"


def maybe_base64_decode(value: str) -> bytes | None:
    compact = re.sub(r"\s+", "", value)
    if not compact:
        return None
    padded = compact + ("=" * (-len(compact) % 4))
    try:
        return base64.b64decode(padded, validate=True)
    except ValueError:
        return None


class ConfluenceClient:
    def __init__(self, target: SpaceTarget, api_key: str) -> None:
        self.target = target
        self.auth = authorization_header(api_key)

    def get_json(self, path: str, params: dict[str, str] | None = None) -> Any:
        return self.request_json("GET", path, params=params)

    def post_json(self, path: str, body: dict[str, Any]) -> Any:
        return self.request_json("POST", path, body=body)

    def put_json(self, path: str, body: dict[str, Any]) -> Any:
        return self.request_json("PUT", path, body=body)

    def legacy_get_json(self, path: str, params: dict[str, str] | None = None) -> Any:
        return self.request_json("GET", path, params=params, base_url=self.target.rest_base)

    def legacy_post_json(self, path: str, body: dict[str, Any]) -> Any:
        return self.request_json("POST", path, body=body, base_url=self.target.rest_base)

    def legacy_put_json(self, path: str, body: dict[str, Any]) -> Any:
        return self.request_json("PUT", path, body=body, base_url=self.target.rest_base)

    def request_json(
        self,
        method: str,
        path: str,
        params: dict[str, str] | None = None,
        body: dict[str, Any] | None = None,
        base_url: str | None = None,
    ) -> Any:
        query = urllib.parse.urlencode(params or {})
        url = f"{base_url or self.target.api_base}{path}"
        if query:
            url = f"{url}?{query}"
        data = None
        headers = {
            "Accept": "application/json",
            "Authorization": self.auth,
            "Content-Type": "application/json",
        }
        if body is not None:
            data = json.dumps(body).encode("utf-8")

        request = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(request, timeout=30) as response:
                payload = response.read().decode("utf-8")
        except urllib.error.HTTPError as exc:
            detail = exc.read().decode("utf-8", errors="replace")
            raise ConfluenceHTTPError(method, url, exc.code, detail) from exc
        except urllib.error.URLError as exc:
            raise RuntimeError(f"{method} {url} failed: {exc.reason}") from exc

        if not payload:
            return {}
        return json.loads(payload)

    def resolve_space(self) -> tuple[str, str]:
        try:
            space_id = self.get_v2_space_id()
            return "v2", space_id
        except ConfluenceHTTPError as exc:
            if exc.status != 404:
                raise
            print(
                f"V2 space lookup returned 404; falling back to /rest/api/content for {self.target.key}."
            )

        quoted_key = urllib.parse.quote(self.target.key, safe="")
        try:
            self.legacy_get_json(f"/space/{quoted_key}", {"expand": "homepage"})
        except ConfluenceHTTPError as exc:
            if exc.status in {401, 403}:
                raise RuntimeError(
                    "Confluence rejected the configured credentials. "
                    "Set CONFLUENCE_API_KEY to one of: "
                    "'email@example.com:atlassian_api_token', "
                    "'Basic <base64(email@example.com:atlassian_api_token)>', "
                    "a raw base64-encoded 'email@example.com:atlassian_api_token', "
                    "or 'Bearer <oauth_access_token>'. The publishing user must also "
                    f"have access to the {self.target.key!r} Confluence space."
                ) from exc
            raise
        return "v1", self.target.key

    def get_v2_space_id(self) -> str:
        payload = self.get_json("/spaces", {"keys": self.target.key, "limit": "1"})
        results = payload.get("results", [])
        for space in results:
            if space.get("key") == self.target.key:
                return str(space["id"])
        raise RuntimeError(f"Could not find Confluence space {self.target.key!r}")

    def find_page(self, mode: str, space_ref: str, title: str) -> dict[str, Any] | None:
        if mode == "v1":
            return self.find_page_v1(space_ref, title)
        return self.find_page_v2(space_ref, title)

    def find_page_v2(self, space_id: str, title: str) -> dict[str, Any] | None:
        payload = self.get_json(
            "/pages",
            {
                "space-id": space_id,
                "title": title,
                "status": "current",
                "body-format": "storage",
                "limit": "25",
            },
        )
        for page in payload.get("results", []):
            if page.get("title") == title and str(page.get("spaceId")) == str(space_id):
                return page
        # The v2 title filter can omit an existing page.  The REST v1 content
        # search is still available on Confluence Cloud and prevents a later
        # create request from failing with a duplicate-title 400.
        return self.find_page_v1(self.target.key, title)

    def find_page_v1(self, space_key: str, title: str) -> dict[str, Any] | None:
        payload = self.legacy_get_json(
            "/content",
            {
                "spaceKey": space_key,
                "title": title,
                "type": "page",
                "status": "current",
                "expand": "version,body.storage,ancestors",
                "limit": "25",
            },
        )
        for page in payload.get("results", []):
            if page.get("title") == title:
                return page
        return None

    def create_page(
        self,
        mode: str,
        space_ref: str,
        title: str,
        storage: str,
        parent_id: str | None,
        message: str,
    ) -> dict[str, Any]:
        if mode == "v1":
            return self.create_page_v1(space_ref, title, storage, parent_id)
        return self.create_page_v2(space_ref, title, storage, parent_id, message)

    def create_page_v2(
        self,
        space_id: str,
        title: str,
        storage: str,
        parent_id: str | None,
        message: str,
    ) -> dict[str, Any]:
        body: dict[str, Any] = {
            "spaceId": space_id,
            "status": "current",
            "title": title,
            "body": {"representation": "storage", "value": storage},
        }
        if parent_id:
            body["parentId"] = parent_id
        if message:
            body["version"] = {"message": message}
        return self.post_json("/pages", body)

    def create_page_v1(
        self,
        space_key: str,
        title: str,
        storage: str,
        parent_id: str | None,
    ) -> dict[str, Any]:
        body: dict[str, Any] = {
            "type": "page",
            "title": title,
            "space": {"key": space_key},
            "body": {"storage": {"representation": "storage", "value": storage}},
        }
        if parent_id:
            body["ancestors"] = [{"id": parent_id}]
        return self.legacy_post_json("/content", body)

    def update_page(
        self,
        mode: str,
        page: dict[str, Any],
        space_ref: str,
        title: str,
        storage: str,
        parent_id: str | None,
        message: str,
    ) -> dict[str, Any]:
        if mode == "v1":
            return self.update_page_v1(page, space_ref, title, storage, parent_id, message)
        return self.update_page_v2(page, space_ref, title, storage, parent_id, message)

    def update_page_v2(
        self,
        page: dict[str, Any],
        space_id: str,
        title: str,
        storage: str,
        parent_id: str | None,
        message: str,
    ) -> dict[str, Any]:
        page_id = str(page["id"])
        version_number = int(page.get("version", {}).get("number", 1)) + 1
        body = {
            "id": page_id,
            "spaceId": space_id,
            "status": "current",
            "title": title,
            "body": {"representation": "storage", "value": storage},
            "version": {
                "number": version_number,
                "minorEdit": True,
                "message": message,
            },
        }
        if parent_id:
            body["parentId"] = parent_id
        return self.put_json(f"/pages/{page_id}", body)

    def update_page_v1(
        self,
        page: dict[str, Any],
        space_key: str,
        title: str,
        storage: str,
        parent_id: str | None,
        message: str,
    ) -> dict[str, Any]:
        page_id = str(page["id"])
        version_number = int(page.get("version", {}).get("number", 1)) + 1
        body: dict[str, Any] = {
            "id": page_id,
            "type": "page",
            "title": title,
            "space": {"key": space_key},
            "body": {"storage": {"representation": "storage", "value": storage}},
            "version": {
                "number": version_number,
                "minorEdit": True,
                "message": message,
            },
        }
        if parent_id:
            body["ancestors"] = [{"id": parent_id}]
        return self.legacy_put_json(f"/content/{page_id}", body)


class ConfluenceHTTPError(RuntimeError):
    def __init__(self, method: str, url: str, status: int, detail: str) -> None:
        self.method = method
        self.url = url
        self.status = status
        self.detail = detail
        super().__init__(f"{method} {url} failed: HTTP {status}: {detail}")


def discover_pages(
    docs_root: Path,
    include_glob: str,
    excludes: list[str],
    skip_generated_kind: bool,
) -> list[DocPage]:
    pages: list[DocPage] = []
    for path in sorted(docs_root.glob(include_glob)):
        if not path.is_file() or path.suffix.lower() != ".md":
            continue
        rel = path.relative_to(docs_root)
        rel_posix = rel.as_posix()
        if any(fnmatch.fnmatch(rel_posix, pattern) for pattern in excludes):
            continue
        if is_generated_artifact(rel):
            continue

        text = path.read_text(encoding="utf-8")
        if "<!-- confluence: skip -->" in text[:2000].lower():
            continue
        if skip_generated_kind and re.search(r"<!--\s*kind:\s*generated\b", text[:2000], re.I):
            continue

        pages.append(
            DocPage(
                path=path,
                rel=rel,
                title=page_title(path, rel, text),
                parent_rel=parent_for(rel),
                sha256=hashlib.sha256(text.encode("utf-8")).hexdigest(),
            )
        )

    known = {page.rel for page in pages}
    for page in pages:
        while page.parent_rel and page.parent_rel not in known:
            page.parent_rel = parent_for(page.parent_rel)

    return sorted(pages, key=publish_order)


def is_generated_artifact(rel: Path) -> bool:
    parts = [part.lower() for part in rel.parts]
    name = rel.name.lower()
    return (
        "generated" in parts
        or name.endswith(".generated.md")
        or name.endswith("-generated.md")
    )


def parent_for(rel: Path) -> Path | None:
    if rel.as_posix() == "README.md":
        return None
    if rel.name == "README.md":
        return Path("README.md")
    if rel.parent == Path("."):
        return Path("README.md")
    readme = rel.parent / "README.md"
    if readme == rel:
        return Path("README.md")
    return readme


def publish_order(page: DocPage) -> tuple[int, int, str]:
    return (len(page.rel.parts), 0 if page.rel.name == "README.md" else 1, page.rel.as_posix())


def page_title(path: Path, rel: Path, text: str) -> str:
    if rel.as_posix() == "README.md":
        return "Docs"
    for line in text.splitlines():
        match = re.match(r"^#\s+(.+?)\s*$", line)
        if match:
            title = strip_markdown(match.group(1)).strip().rstrip("/")
            return title or path.stem
    return strip_markdown(path.stem.replace("-", " ").title())


def strip_markdown(value: str) -> str:
    value = re.sub(r"`([^`]+)`", r"\1", value)
    value = re.sub(r"\*\*([^*]+)\*\*", r"\1", value)
    value = re.sub(r"\*([^*]+)\*", r"\1", value)
    value = re.sub(r"\[([^\]]+)\]\([^)]+\)", r"\1", value)
    return value


def convert_all_markdown(pages: list[DocPage], docs_root: Path, source_base: str) -> None:
    titles_by_rel = {page.rel: page.title for page in pages}
    for page in pages:
        source_url = source_link(source_base, page.rel)
        text = page.path.read_text(encoding="utf-8")
        page.storage = markdown_to_storage(text, page.rel, titles_by_rel, source_url)


def source_link(source_base: str, rel: Path) -> str:
    if not source_base:
        return ""
    base = source_base.rstrip("/")
    return f"{base}/docs/{urllib.parse.quote(rel.as_posix())}"


def markdown_to_storage(
    text: str,
    rel: Path,
    titles_by_rel: dict[Path, str],
    source_url: str,
) -> str:
    lines = text.splitlines()
    blocks: list[str] = []
    paragraph: list[str] = []
    list_stack: list[tuple[str, list[str]]] = []
    blockquote: list[str] = []

    def flush_paragraph() -> None:
        if paragraph:
            rendered = " ".join(item.strip() for item in paragraph).strip()
            if rendered:
                blocks.append(f"<p>{inline(rendered, rel, titles_by_rel)}</p>")
            paragraph.clear()

    def flush_lists() -> None:
        while list_stack:
            tag, items = list_stack.pop()
            blocks.append(f"<{tag}>{''.join(items)}</{tag}>")

    def flush_blockquote() -> None:
        if blockquote:
            body = " ".join(item.strip() for item in blockquote).strip()
            blocks.append(f"<blockquote><p>{inline(body, rel, titles_by_rel)}</p></blockquote>")
            blockquote.clear()

    def flush_open() -> None:
        flush_paragraph()
        flush_blockquote()
        flush_lists()

    i = 0
    while i < len(lines):
        line = lines[i]
        stripped = line.strip()

        if not stripped:
            flush_open()
            i += 1
            continue

        fence = re.match(r"^```(\w+)?\s*$", stripped)
        if fence:
            flush_open()
            language = fence.group(1) or "text"
            code_lines: list[str] = []
            i += 1
            while i < len(lines) and not lines[i].strip().startswith("```"):
                code_lines.append(lines[i])
                i += 1
            blocks.append(code_macro("\n".join(code_lines), language))
            i += 1
            continue

        table = read_table(lines, i)
        if table:
            flush_open()
            html_table, consumed = table
            blocks.append(table_to_storage(html_table, rel, titles_by_rel))
            i += consumed
            continue

        heading = re.match(r"^(#{1,6})\s+(.+?)\s*$", line)
        if heading:
            flush_open()
            level = len(heading.group(1))
            content = inline(heading.group(2), rel, titles_by_rel)
            blocks.append(f"<h{level}>{content}</h{level}>")
            i += 1
            continue

        if stripped == "---":
            flush_open()
            blocks.append("<hr />")
            i += 1
            continue

        if stripped.startswith(">"):
            flush_paragraph()
            flush_lists()
            blockquote.append(stripped.lstrip(">").strip())
            i += 1
            continue

        item = re.match(r"^(\s*)([-*+]|\d+\.)\s+(.+)$", line)
        if item:
            flush_paragraph()
            flush_blockquote()
            tag = "ol" if item.group(2).endswith(".") else "ul"
            text_item = inline(item.group(3), rel, titles_by_rel)
            if not list_stack or list_stack[-1][0] != tag:
                flush_lists()
                list_stack.append((tag, []))
            list_stack[-1][1].append(f"<li>{text_item}</li>")
            i += 1
            continue

        flush_blockquote()
        flush_lists()
        paragraph.append(line)
        i += 1

    flush_open()
    if source_url:
        source = (
            '<p><em>Source: '
            f'<a href="{html.escape(source_url, quote=True)}">{html.escape(rel.as_posix())}</a>'
            "</em></p>"
        )
        blocks.append(source)
    return "\n".join(blocks)


def read_table(lines: list[str], start: int) -> tuple[list[list[str]], int] | None:
    if start + 1 >= len(lines):
        return None
    header = lines[start].strip()
    separator = lines[start + 1].strip()
    if "|" not in header or not re.match(r"^\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?$", separator):
        return None
    rows = [split_table_row(header)]
    i = start + 2
    while i < len(lines) and "|" in lines[i]:
        rows.append(split_table_row(lines[i].strip()))
        i += 1
    return rows, i - start


def split_table_row(line: str) -> list[str]:
    line = line.strip()
    if line.startswith("|"):
        line = line[1:]
    if line.endswith("|"):
        line = line[:-1]
    return [cell.strip() for cell in line.split("|")]


def table_to_storage(rows: list[list[str]], rel: Path, titles_by_rel: dict[Path, str]) -> str:
    header, *body = rows
    rendered = ["<table><tbody><tr>"]
    rendered.extend(f"<th>{inline(cell, rel, titles_by_rel)}</th>" for cell in header)
    rendered.append("</tr>")
    for row in body:
        rendered.append("<tr>")
        rendered.extend(f"<td>{inline(cell, rel, titles_by_rel)}</td>" for cell in row)
        rendered.append("</tr>")
    rendered.append("</tbody></table>")
    return "".join(rendered)


def code_macro(code: str, language: str) -> str:
    escaped_lang = html.escape(language, quote=True)
    cdata = code.replace("]]>", "]]]]><![CDATA[>")
    return (
        '<ac:structured-macro ac:name="code">'
        '<ac:parameter ac:name="language">'
        f"{escaped_lang}"
        "</ac:parameter>"
        f"<ac:plain-text-body><![CDATA[{cdata}]]></ac:plain-text-body>"
        "</ac:structured-macro>"
    )


def inline(value: str, rel: Path, titles_by_rel: dict[Path, str]) -> str:
    placeholders: list[str] = []

    def stash(rendered: str) -> str:
        token = f"\u0000{len(placeholders)}\u0000"
        placeholders.append(rendered)
        return token

    def code_repl(match: re.Match[str]) -> str:
        return stash(f"<code>{html.escape(match.group(1))}</code>")

    value = re.sub(r"`([^`]+)`", code_repl, value)
    escaped = html.escape(value, quote=False)

    def link_repl(match: re.Match[str]) -> str:
        text = restore(match.group(1), placeholders)
        href = html.unescape(match.group(2).strip())
        return stash(render_link(text, href, rel, titles_by_rel))

    escaped = re.sub(r"\[([^\]]+)\]\(([^)]+)\)", link_repl, escaped)
    escaped = re.sub(r"\*\*([^*]+)\*\*", r"<strong>\1</strong>", escaped)
    escaped = re.sub(r"\*([^*]+)\*", r"<em>\1</em>", escaped)

    return restore(escaped, placeholders)


def restore(value: str, placeholders: list[str]) -> str:
    for index, replacement in enumerate(placeholders):
        value = value.replace(f"\u0000{index}\u0000", replacement)
    return value


def render_link(text: str, href: str, rel: Path, titles_by_rel: dict[Path, str]) -> str:
    if re.match(r"^[a-z][a-z0-9+.-]*:", href, re.I) or href.startswith("#"):
        return f'<a href="{html.escape(href, quote=True)}">{text}</a>'

    target_href, _, _anchor = href.partition("#")
    if target_href:
        target = resolve_doc_link(rel, target_href)
        if target is None:
            return f'<a href="{html.escape(href, quote=True)}">{text}</a>'
        target = normalize_markdown_target(target)
        if target in titles_by_rel:
            title = html.escape(titles_by_rel[target], quote=True)
            label = strip_tags(text)
            cdata = label.replace("]]>", "]]]]><![CDATA[>")
            return (
                "<ac:link>"
                f'<ri:page ri:content-title="{title}" />'
                f"<ac:plain-text-link-body><![CDATA[{cdata}]]></ac:plain-text-link-body>"
                "</ac:link>"
            )
    return f'<a href="{html.escape(href, quote=True)}">{text}</a>'


def resolve_doc_link(rel: Path, href: str) -> Path | None:
    decoded = urllib.parse.unquote(href)
    joined = posixpath.normpath(posixpath.join(rel.parent.as_posix(), decoded))
    if joined == "." or joined == ".." or joined.startswith("../"):
        return None
    return Path(joined)


def normalize_markdown_target(target: Path) -> Path:
    if target.suffix.lower() == ".md":
        return target
    if target.name:
        candidate = target / "README.md"
        return candidate
    return target


def strip_tags(value: str) -> str:
    return re.sub(r"<[^>]+>", "", value)


def existing_storage(page: dict[str, Any]) -> str:
    return page.get("body", {}).get("storage", {}).get("value", "")


def existing_parent_id(page: dict[str, Any]) -> str | None:
    parent_id = page.get("parentId")
    if parent_id:
        return str(parent_id)

    ancestors = page.get("ancestors") or []
    if ancestors:
        return str(ancestors[-1].get("id"))
    return None


def root_page_storage(title: str, source_base: str) -> str:
    escaped_title = html.escape(title)
    blocks = [
        f"<h1>{escaped_title}</h1>",
        "<p>Repository documentation published from GitHub.</p>",
    ]
    if source_base:
        source = html.escape(source_base.rstrip("/"), quote=True)
        blocks.append(f'<p><em>Source: <a href="{source}">{source}</a></em></p>')
    return "\n".join(blocks)


def ensure_root_page(
    client: ConfluenceClient,
    api_mode: str,
    space_ref: str,
    title: str,
    dry_run: bool,
    source_base: str,
) -> str:
    existing = client.find_page(api_mode, space_ref, title)
    if existing is not None:
        print(f"Using existing root page {title!r}.")
        return str(existing["id"])
    if dry_run:
        print(f"[dry-run] create root page {title!r}")
        return f"dry-run:{title}"

    created = client.create_page(
        api_mode,
        space_ref,
        title,
        root_page_storage(title, source_base),
        parent_id=None,
        message="docs sync root page",
    )
    print(f"created root page {title!r}")
    return str(created["id"])


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--space-url", required=True)
    parser.add_argument("--api-key", required=True)
    parser.add_argument("--root-title", default="Enforcement Proxy")
    parser.add_argument("--docs-root", default="docs")
    parser.add_argument("--include-glob", default="**/*.md")
    parser.add_argument("--exclude", action="append", default=["generated/**", "**/*.generated.md"])
    parser.add_argument("--skip-generated-kind", action="store_true")
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--offline", action="store_true")
    parser.add_argument("--source-base", default="")
    args = parser.parse_args()

    docs_root = (REPO_ROOT / args.docs_root).resolve()
    pages = discover_pages(
        docs_root=docs_root,
        include_glob=args.include_glob,
        excludes=args.exclude,
        skip_generated_kind=args.skip_generated_kind,
    )
    if not pages:
        print("No Markdown pages matched.", file=sys.stderr)
        return 1

    convert_all_markdown(pages, docs_root, args.source_base)
    target = parse_space_url(args.space_url)

    print(f"Confluence space: {target.web_space_url}")
    print(f"Confluence root page: {args.root_title!r}")
    print(f"Markdown pages: {len(pages)}")
    for page in pages:
        parent = page.parent_rel.as_posix() if page.parent_rel else args.root_title
        print(f"- {page.rel.as_posix()} -> {page.title!r} (parent: {parent})")

    if args.offline:
        print("Offline mode: not contacting Confluence.")
        return 0

    client = ConfluenceClient(target, args.api_key)
    api_mode, space_ref = client.resolve_space()
    print(f"Confluence API mode: {api_mode}")
    root_page_id = ensure_root_page(
        client, api_mode, space_ref, args.root_title, args.dry_run, args.source_base
    )
    page_ids: dict[Path, str] = {}
    created = updated = unchanged = 0

    for page in pages:
        parent_id = page_ids.get(page.parent_rel) if page.parent_rel else root_page_id
        existing = client.find_page(api_mode, space_ref, page.title)
        message = f"docs sync {page.sha256[:12]}"

        if existing is None:
            if args.dry_run:
                print(f"[dry-run] create {page.title!r}")
                page_ids[page.rel] = f"dry-run:{page.title}"
            else:
                created_page = client.create_page(
                    api_mode, space_ref, page.title, page.storage, parent_id, message
                )
                page_ids[page.rel] = str(created_page["id"])
                created += 1
                print(f"created {page.title!r}")
            continue

        page_ids[page.rel] = str(existing["id"])
        parent_matches = existing_parent_id(existing) == str(parent_id)
        if existing_storage(existing).strip() == page.storage.strip() and parent_matches:
            unchanged += 1
            print(f"unchanged {page.title!r}")
            continue

        if args.dry_run:
            print(f"[dry-run] update {page.title!r}")
        else:
            client.update_page(
                api_mode, existing, space_ref, page.title, page.storage, parent_id, message
            )
            updated += 1
            print(f"updated {page.title!r}")

    if args.dry_run:
        print("Dry run complete: no Confluence pages were written.")
    else:
        print(f"Done: {created} created, {updated} updated, {unchanged} unchanged.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
