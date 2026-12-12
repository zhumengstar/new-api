import requests

CDP_URL = "http://127.0.0.1:19222"
tabs = requests.get(f"{CDP_URL}/json").json()
for t in tabs:
    if t.get("type") == "page":
        print(f" - [{t.get('id')}] {t.get('title')} -> {t.get('url')}")
