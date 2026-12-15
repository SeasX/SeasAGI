"""SeasAGI local gateway client (Python, standard library only).

The SeasAGI desktop app (or its headless mode) serves an
OpenAI-compatible API on http://127.0.0.1:4318/v1. This wrapper is the
thin convenience layer over that endpoint: it knows the default base
URL, sends the local access token, and surfaces gateway errors plainly.
Anything the plain OpenAI API shape does not cover stays a plain HTTP
call away — this package deliberately does not hide the wire format.

    from seasagi import SeasAGI

    gw = SeasAGI(token="...")            # local access token from the app
    print(gw.models())                   # models the gateway can serve
    reply = gw.chat([{"role": "user", "content": "hello"}])
    print(reply["choices"][0]["message"]["content"])
"""

from __future__ import annotations

import json
import os
import urllib.error
import urllib.request

__all__ = ["SeasAGI", "SeasAGIError"]
__version__ = "0.3.0"

DEFAULT_BASE_URL = "http://127.0.0.1:4318/v1"


class SeasAGIError(RuntimeError):
    """Raised when the gateway answers with a non-2xx status."""

    def __init__(self, status: int, body: str):
        super().__init__(f"SeasAGI gateway returned {status}: {body[:200]}")
        self.status = status
        self.body = body


class SeasAGI:
    """Client for one local SeasAGI gateway."""

    def __init__(self, base_url: str | None = None, token: str | None = None,
                 timeout: float = 120.0):
        self.base_url = (base_url or os.environ.get("SEASAGI_BASE_URL")
                         or DEFAULT_BASE_URL).rstrip("/")
        # The local access token is shown in the app under
        # Settings -> Local Access Token. SEASAGI_TOKEN is the env
        # fallback; there is no default — an unauthenticated local
        # gateway would be reachable by every local process.
        self.token = token or os.environ.get("SEASAGI_TOKEN") or ""
        self.timeout = timeout

    # -- wire ---------------------------------------------------------
    def _request(self, method: str, path: str, payload: dict | None = None) -> dict:
        data = None
        headers = {"Accept": "application/json"}
        if self.token:
            headers["Authorization"] = f"Bearer {self.token}"
        if payload is not None:
            data = json.dumps(payload).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(self.base_url + path, data=data,
                                     headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                raw = resp.read().decode("utf-8")
        except urllib.error.HTTPError as e:
            raise SeasAGIError(e.code, e.read().decode("utf-8", "replace")) from None
        return json.loads(raw) if raw else {}

    # -- API ----------------------------------------------------------
    def models(self) -> dict:
        """List the models the gateway can currently serve."""
        return self._request("GET", "/models")

    def chat(self, messages: list[dict], model: str | None = None, **kwargs) -> dict:
        """One chat completion through the gateway's routing.

        Extra keyword arguments are passed through verbatim
        (temperature, max_tokens, ...). When model is omitted the
        gateway's configured default / combo routing decides.
        """
        payload: dict = {"messages": messages}
        if model:
            payload["model"] = model
        payload.update(kwargs)
        return self._request("POST", "/chat/completions", payload)

    def chat_text(self, prompt: str, model: str | None = None, **kwargs) -> str:
        """Single-turn convenience: prompt in, assistant text out."""
        reply = self.chat([{"role": "user", "content": prompt}], model=model, **kwargs)
        return reply["choices"][0]["message"]["content"]
