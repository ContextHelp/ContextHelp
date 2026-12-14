#!/usr/bin/env python3
"""Compare lateral eval metrics between a PR and its base branch.

Reads JSON output from `ctxt lateral eval metrics --json` runs in
$OUT_DIR (pr-*.json + baseline-*.json), produces a markdown table to
$COMMENT_PATH, and sets ${GITHUB_OUTPUT}.regressed = "true|false" when
any per-strategy precision or recall dropped > 0.1 from baseline.
$BASE_REF names the base branch in the comment (default next). A
strategy the baseline did not measure (missing file, failed run, or
unknown strategy) has no delta and never counts as a regression.

The script always exits 0 — gating happens in the calling workflow
step (.github/workflows/lateral-eval.yml's `enforce` step), which
fails the job when steps.compare.outputs.regressed == 'true'. This
split lets the artifact upload + PR comment posting steps run on the
regression path before the workflow fails.
"""

import glob
import json
import os
import sys


def load_json(path: str) -> dict:
    try:
        with open(path) as fh:
            data = json.load(fh)
    except (OSError, json.JSONDecodeError):
        return {"strategies": {}}
    return data if isinstance(data, dict) else {"strategies": {}}


def delta(cur: float, base: "float | None") -> str:
    return "n/a" if base is None else f"{cur - base:+.2f}"


def main() -> int:
    out_dir = os.environ.get("OUT_DIR", "out")
    base_ref = os.environ.get("BASE_REF") or "next"
    comment_path = os.environ.get("COMMENT_PATH", "eval-comment.md")
    regression_threshold = 0.1

    rows = []
    missing = 0
    regressions: list[tuple[str, str, float, float]] = []

    for f in sorted(glob.glob(os.path.join(out_dir, "pr-*.json"))):
        name = os.path.basename(f).replace("pr-", "").replace(".json", "")
        base_f = os.path.join(out_dir, f"baseline-{name}.json")
        pr = load_json(f)
        base = load_json(base_f)
        for sid, m in pr.get("strategies", {}).items():
            p = m.get("precision", 0.0)
            r = m.get("recall", 0.0)
            bm = base.get("strategies", {}).get(sid)
            if bm is None:
                missing += 1
                rows.append((name, sid, p, r, None, None))
                continue
            bp = bm.get("precision", 0.0)
            br = bm.get("recall", 0.0)
            rows.append((name, sid, p, r, bp, br))
            if p - bp < -regression_threshold or r - br < -regression_threshold:
                regressions.append((name, sid, p - bp, r - br))

    lines = [f"## Lateral Eval — precision/recall vs {base_ref}", ""]
    if not rows:
        lines.append("_No PR fixture metrics produced — check the eval step output._")
    else:
        lines.append("| Fixture | Strategy | Precision | Recall | Δ Precision | Δ Recall |")
        lines.append("|---|---|---|---|---|---|")
        for name, sid, p, r, bp, br in rows:
            lines.append(f"| {name} | {sid} | {p:.2f} | {r:.2f} | {delta(p, bp)} | {delta(r, br)} |")
        if missing:
            lines.append("")
            lines.append(f"_No baseline from `{base_ref}` for {missing} {'strategy' if missing == 1 else 'strategies'} (n/a): not compared._")

    if regressions:
        lines.append("")
        lines.append("### REGRESSIONS (precision or recall dropped > 0.1)")
        for name, sid, dp, dr in regressions:
            lines.append(f"- {name}/{sid}: ΔP={dp:+.2f} ΔR={dr:+.2f}")

    with open(comment_path, "w") as fh:
        fh.write("\n".join(lines) + "\n")

    output_path = os.environ.get("GITHUB_OUTPUT")
    if output_path:
        with open(output_path, "a") as fh:
            fh.write(f"regressed={'true' if regressions else 'false'}\n")

    # Print the table for the workflow log.
    print("\n".join(lines))
    return 0


if __name__ == "__main__":
    sys.exit(main())
