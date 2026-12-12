import requests

CDP_URL = "http://127.0.0.1:19222"
ver = requests.get(f"{CDP_URL}/json/version").json()
print("=== Connected Browser Info ===")
print("Browser:", ver.get("Browser"))
print("User-Agent:", ver.get("User-Agent"))
assert "Linux" in ver.get("User-Agent", ""), "ERROR: Not connected to Server Linux Chrome!"

tabs = requests.get(f"{CDP_URL}/json").json()
print(f"\n=== Server Chrome Open Tabs ({len(tabs)}) ===")
for t in tabs:
    if t.get("type") == "page":
        print(f" - [{t.get('id')}] {t.get('title')} -> {t.get('url')}")
