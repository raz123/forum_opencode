#!/usr/bin/env python3
"""Pre-debate research pass for the Shia-Sunni expert debates.

Runs the local OpenCode CLI with web tools available to compile one tradition's
research dossier on a proposition. The dossier is unverified model-compiled
research: it is labelled as such in the debate records, and the debate agents
are told to treat it as working notes, not verified fact.

Usage:
  python3 scripts/research_dossier.py --tradition Shia --persona-file prompts/shia_expert.txt \
      --motion "..." --scope "..." --focus "..." --model opencode-go/... --out dossiers/shia.md
"""
import argparse
import datetime
import os
import shutil
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import opencode_agent as bridge  # noqa: E402


def build_prompt(args, persona):
    return f"""You are preparing a research dossier before a formal {args.tradition} expert debate.

PERSONA AND STANDARDS
{persona.strip()}

YOUR TASK
Research the {args.tradition} tradition's most authoritative primary works on the proposition below, check what you can online, and write a concise English dossier (keep Arabic technical terms where needed).

TOOL RULES (IMPORTANT)
- The built-in "web search" tool is disabled in this headless environment and aborts the run. NEVER call it.
- If you check the web, use only the code-execution tool (execute) to call fetch() on specific URLs you know: for example Wikipedia's REST API (https://en.wikipedia.org/api/rest_v1/page/summary/<Title>, or the action=query&list=search API), api.quran.com, sunnah.com, al-islam.org, en.wikisource.org, shamela.ws, iranicaonline.org, or publisher/encyclopedia pages. Parse the response with simple string/regex/JSON handling and print only what you need.
- Make at most about 8 fetch calls in total. If a page returns 403 or 404, note that and move on; do not retry endlessly.
- You may rely on your own knowledge for well-known works and positions, but label anything you could not confirm as "unverified". Never fabricate a citation, a URL, or a fetch you did not perform.

PROPOSITION UNDER DEBATE
{args.motion}

SCOPE
{args.scope}

RESEARCH FOCUS
{args.focus}

METHOD AND REQUIREMENTS
- Identify 8-15 top primary works of the {args.tradition} tradition bearing on the proposition: title, author, date/century, and what each work says or argues on the question. Prefer the tradition's own classical authorities; add modern academic scholarship where useful.
- Formulate the tradition's strongest arguments on its side of the proposition, with precise citations (Quran verse, hadith collection/number/grading if known, volume/page if found).
- State the strongest counterarguments from the other tradition and how this tradition answers them.
- Be honest about uncertainty: if you could not verify a page, a hadith grading, a historical detail or a URL, write "unverified" or "uncertain". Never fabricate a citation, hadith, grading or URL.
- Do not over-research: this is a working bibliography and argument outline, not a full literature review. Finish well within 10 minutes.
- Keep the dossier to roughly {args.max_words} words.
- Start directly with "## Core position" and use these sections:
  ## Core position
  ## Principal works
  ## Strongest arguments and evidence
  ## Anticipated objections and responses
  ## Uncertainties and unverified points
  ## Sources checked online
- Output ONLY the dossier markdown. No preamble, no closing remarks.

This is your working research dossier for the debate, not a published paper.
"""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--tradition", required=True, choices=["Shia", "Sunni"])
    ap.add_argument("--persona-file", required=True)
    ap.add_argument("--motion", required=True)
    ap.add_argument("--scope", default="")
    ap.add_argument("--focus", default="")
    ap.add_argument("--model", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--cli", default=None)
    ap.add_argument("--timeout", type=int, default=600)
    ap.add_argument("--attempts", type=int, default=2)
    ap.add_argument("--max-words", type=int, default=900)
    args = ap.parse_args()

    cli = bridge.find_opencode_cli(args.cli)
    if not cli:
        print("could not find an opencode CLI; pass --cli PATH or set OPENCODE_CLI", file=sys.stderr)
        sys.exit(2)
    try:
        with open(args.persona_file, encoding="utf-8") as fh:
            persona = fh.read()
    except OSError as exc:
        print(f"could not read persona file: {exc}", file=sys.stderr)
        sys.exit(2)

    prompt = build_prompt(args, persona)
    text, last_err = None, None
    for attempt in range(1, args.attempts + 1):
        sandbox = tempfile.mkdtemp(prefix="forum-research-")
        try:
            out = bridge.run_model(cli, args.model, prompt, sandbox, args.timeout, forgive=True)
        except Exception as exc:  # noqa: BLE001
            last_err = str(exc)
            print(f"research attempt {attempt}/{args.attempts} failed: {last_err}", file=sys.stderr)
            continue
        finally:
            shutil.rmtree(sandbox, ignore_errors=True)
        if len(out.strip()) >= 500:
            text = out.strip()
            break
        last_err = "research output was too short"
        print(f"research attempt {attempt}/{args.attempts} too short ({len(out.strip())} chars)", file=sys.stderr)
    if not text:
        print(f"research failed: {last_err}", file=sys.stderr)
        sys.exit(1)

    header = (
        f"<!-- Research dossier compiled before the debate by the {args.tradition} expert research pass "
        f"(model: {args.model}, {datetime.datetime.now(datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')}). "
        "Unverified model-compiled research notes; not a published source. -->\n\n"
    )
    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as fh:
        fh.write(header + text + "\n")
    print(f"wrote {args.out} ({len(text)} chars)", file=sys.stderr)


if __name__ == "__main__":
    main()
