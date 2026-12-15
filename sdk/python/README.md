# seasagi (Python)

Thin client for the SeasAGI local gateway. Standard library only —
no dependencies.

```python
from seasagi import SeasAGI

gw = SeasAGI(token="<local access token from the app>")
print(gw.chat_text("Summarize this repo in one line."))
```

The gateway must be running — either the SeasAGI desktop app or its
headless mode (`SEASAGI_HEADLESS=1`, see `docs/headless-and-sdks.md`
in the repository). Base URL defaults to `http://127.0.0.1:4318/v1`
and can be overridden with the `base_url` argument or `SEASAGI_BASE_URL`.
