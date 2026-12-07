"""A stand-in for a realm's draw command, for the opt-in test of internal/uimeasure (browser_test.go).

It reads a plan (the one argument, a JSON file): {"rules": FILE, "config": {...}, "out": FILE, "draws": [{"name",
"page", "width", "height", "mode"}]}. It opens each page in a window of that width, evaluates the rules with the
config, and writes {"browser", "draws": [{"name", "target", "findings"}]} to out. A page's own scripts never run,
and nothing but a local file is fetched. It needs Playwright and its Chromium: the test names the folder that holds them.
"""
import json
import sys

from playwright.sync_api import sync_playwright


def main():
    with open(sys.argv[1], encoding="utf-8") as f:
        plan = json.load(f)
    with open(plan["rules"], encoding="utf-8") as f:
        rules = f.read()
    result = {"browser": "", "draws": []}
    with sync_playwright() as p:
        browser = p.chromium.launch()
        for draw in plan["draws"]:
            context = browser.new_context(viewport={"width": draw["width"], "height": draw["height"]},
                                          java_script_enabled=False, color_scheme="light")
            context.route("**/*", lambda route: route.continue_() if route.request.url.startswith("file:") else route.abort())
            tab = context.new_page()
            tab.goto(draw["page"], wait_until="load")
            if draw["mode"] == "dark":
                tab.evaluate("() => { document.documentElement.dataset.theme = 'dark'; }")
            tab.evaluate("() => document.fonts.ready.then(() => true)")
            drawn = tab.evaluate(rules, plan["config"])
            result["draws"].append({"name": draw["name"], "target": drawn["target"], "findings": drawn["findings"]})
            context.close()
        result["browser"] = "chromium " + browser.version
        browser.close()
    with open(plan["out"], "w", encoding="utf-8") as f:
        json.dump(result, f, indent=1)
        f.write("\n")


if __name__ == "__main__":
    main()
