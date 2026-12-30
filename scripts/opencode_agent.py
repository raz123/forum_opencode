#!/usr/bin/env python3
"""Forum command-provider bridge backed by the local OpenCode CLI.

Reads one Forum protocol packet from stdin, asks the configured OpenCode
model for a single JSON reply, validates the reply shape locally, and prints
the JSON object to stdout. Diagnostics go to stderr only.

The agent runs in a scratch directory and is told not to use tools; it sees
only the packet the Forum engine provides (including blindness rules).
"""
import argparse
import datetime
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile

ANSI_RE = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]")
FENCE_RE = re.compile(r"```(?:json)?\s*(.*?)```", re.S)


def log(msg):
    print(f"[opencode-agent] {msg}", file=sys.stderr, flush=True)


def find_opencode_cli(explicit=None):
    """Locate an OpenCode CLI binary.

    Order: explicit --cli flag, the OPENCODE_CLI environment variable, any
    `opencode` / `opencode-cli` on PATH, then the desktop app's bundled CLI
    under ~/Library/Application Support/rune-opencode.* (newest first).
    """
    for cand in (explicit, os.environ.get("OPENCODE_CLI")):
        if cand:
            return cand
    for name in ("opencode", "opencode-cli"):
        found = shutil.which(name)
        if found:
            return found
    support = os.path.expanduser("~/Library/Application Support")
    try:
        entries = sorted(
            (os.path.join(support, e) for e in os.listdir(support) if e.startswith("rune-opencode")),
            reverse=True,
        )
    except OSError:
        entries = []
    matches = []
    for entry in entries:
        cli_root = os.path.join(entry, "cli")
        try:
            for version in sorted(os.listdir(cli_root), reverse=True):
                cand = os.path.join(cli_root, version, "opencode-cli")
                if os.path.isfile(cand) and os.access(cand, os.X_OK):
                    matches.append(cand)
        except OSError:
            continue
    if matches:
        return matches[0]
    return None


def extract_text_from_events(stdout):
    """Collect assistant text parts from `opencode run --format json` output."""
    parts = []
    for line in stdout.splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            ev = json.loads(line)
        except Exception:
            continue
        if isinstance(ev, dict) and ev.get("type") == "text":
            part = ev.get("part") or {}
            if isinstance(part, dict) and isinstance(part.get("text"), str):
                parts.append(part["text"])
    if parts:
        return "".join(parts)
    # Fallback for plain output.
    return ANSI_RE.sub("", stdout)


def decode_candidates(text):
    text = ANSI_RE.sub("", text).strip()
    if not text:
        return []
    out = []
    for m in FENCE_RE.finditer(text):
        cand = m.group(1).strip()
        try:
            obj = json.loads(cand)
            if isinstance(obj, dict):
                out.append(obj)
        except Exception:
            pass
    # Try the whole text, then every '{' as a start via raw_decode.
    try:
        obj = json.loads(text)
        if isinstance(obj, dict):
            out.append(obj)
    except Exception:
        pass
    dec = json.JSONDecoder()
    idx = 0
    while True:
        idx = text.find("{", idx)
        if idx < 0:
            break
        try:
            obj, end = dec.raw_decode(text[idx:])
            if isinstance(obj, dict):
                out.append(obj)
            idx += max(end, 1)
        except Exception:
            idx += 1
    # De-duplicate while preserving order.
    seen, uniq = set(), []
    for obj in out:
        key = json.dumps(obj, sort_keys=True)
        if key not in seen:
            seen.add(key)
            uniq.append(obj)
    return uniq


def number_ok(v):
    return isinstance(v, (int, float)) and not isinstance(v, bool) and 0 <= v <= 10


def validate(packet, obj):
    """Return list of human-readable problems; empty means locally valid."""
    kind = packet.get("kind")
    errs = []
    if kind != "evidence_review":
        # Review responses are evidence.Review documents, not agent payloads.
        if obj.get("protocol_version") != "1.0":
            errs.append('protocol_version must be "1.0"')
        if obj.get("session_id") != packet.get("session_id"):
            errs.append(f'session_id must be "{packet.get("session_id")}"')

    if kind == "round":
        if obj.get("side") != packet.get("side"):
            errs.append(f'side must be "{packet.get("side")}"')
        if obj.get("round") != packet.get("round"):
            errs.append(f'round must be {packet.get("round")}')
        if not isinstance(obj.get("argument"), str) or not obj["argument"].strip():
            errs.append("argument must be a non-empty string")
        if "rebuttal" in obj and not isinstance(obj["rebuttal"], str):
            errs.append("rebuttal must be a string")
        ev = obj.get("evidence", [])
        if not isinstance(ev, list):
            errs.append("evidence must be an array")
        else:
            ids = set()
            for i, item in enumerate(ev):
                if not isinstance(item, dict):
                    errs.append(f"evidence[{i}] must be an object")
                    continue
                for field in ("claim", "source", "evidence_type"):
                    if not isinstance(item.get(field), str) or not item[field].strip():
                        errs.append(f"evidence[{i}].{field} is required")
                eid = item.get("id")
                if eid is not None:
                    if not isinstance(eid, str) or not eid.strip():
                        errs.append(f"evidence[{i}].id must be a non-empty string when present")
                    elif eid in ids:
                        errs.append(f"evidence[{i}].id {eid!r} is duplicated")
                    else:
                        ids.add(eid)
        for field in ("concessions", "questions", "uncertainties", "improvements"):
            if field in obj and not isinstance(obj[field], list):
                errs.append(f"{field} must be an array of strings")
        if "request_end" in obj and not isinstance(obj["request_end"], bool):
            errs.append("request_end must be a boolean")
    elif kind == "ballot":
        if obj.get("evaluator") != packet.get("evaluator"):
            errs.append(f'evaluator must be "{packet.get("evaluator")}"')
        scores = obj.get("scores")
        if not isinstance(scores, dict) or set(scores.keys()) != {"FOR", "AGAINST"}:
            errs.append("scores must contain exactly FOR and AGAINST")
        else:
            for side in ("FOR", "AGAINST"):
                cs = scores.get(side)
                if not isinstance(cs, dict) or set(cs.keys()) != {
                    "evidence", "logic", "rebuttal", "intellectual_honesty"
                }:
                    errs.append(
                        f"scores.{side} must contain exactly evidence, logic, rebuttal, intellectual_honesty"
                    )
                else:
                    for k, v in cs.items():
                        if not number_ok(v):
                            errs.append(f"scores.{side}.{k} must be a number from 0 to 10")
        if obj.get("vote") not in ("FOR", "AGAINST", "TIE"):
            errs.append('vote must be "FOR", "AGAINST" or "TIE"')
        if not isinstance(obj.get("rationale"), str) or not obj["rationale"].strip():
            errs.append("rationale must be a non-empty string")
    elif kind == "ratification":
        if obj.get("side") != packet.get("side"):
            errs.append(f'side must be "{packet.get("side")}"')
        if not isinstance(obj.get("accept"), bool):
            errs.append("accept must be a boolean")
        expl = obj.get("explanation", "")
        if not isinstance(expl, str):
            errs.append("explanation must be a string")
        elif obj.get("accept") is False and not expl.strip():
            errs.append("explanation is required when accept is false")
    elif kind == "evidence_review":
        entry = packet.get("entry") or {}
        cid = obj.get("claim_id")
        if cid not in (None, "", entry.get("id")):
            errs.append(f'claim_id must be "{entry.get("id")}" when present')
        if obj.get("outcome") not in ("supports", "contradicts", "inconclusive", "unreviewed"):
            errs.append('outcome must be "supports", "contradicts", "inconclusive" or "unreviewed"')
        note = obj.get("note")
        if not isinstance(note, str) or not note.strip():
            errs.append("note must be a non-empty string saying what was checked and what was not")
        if "source" in obj and not isinstance(obj["source"], str):
            errs.append("source must be a string")
    else:
        errs.append(f"unknown packet kind {kind!r}")
    return errs


def choose_candidate(candidates, packet):
    """Pick the candidate that passes local validation, else the richest one."""
    best, best_errs = None, None
    identity = {"protocol_version", "session_id"}
    if packet.get("kind") == "round":
        identity |= {"argument", "side", "round"}
    elif packet.get("kind") == "ballot":
        identity |= {"scores", "vote", "evaluator"}
    elif packet.get("kind") == "ratification":
        identity |= {"accept", "side"}
    elif packet.get("kind") == "evidence_review":
        identity |= {"outcome", "note"}
    ordered = sorted(
        candidates,
        key=lambda o: (len(identity & set(o.keys())), len(json.dumps(o))),
        reverse=True,
    )
    for obj in ordered:
        errs = validate(packet, obj)
        if not errs:
            return obj, []
        if best is None:
            best, best_errs = obj, errs
    return best, best_errs or ["no JSON object found in model response"]


def build_review_prompt(packet, model, failure_note=None, previous=None, allow_tools=False):
    entry = packet.get("entry") or {}
    if allow_tools:
        access = ("You may use the code-execution tool (execute) with fetch() to retrieve a cited URL or check a source online. "
                  "Do NOT call the built-in 'web search' tool: it is disabled in this headless runner and aborts the run. "
                  "Do not modify files or run unrelated commands. Record in \"note\" what you checked and which URLs you actually fetched.")
        confirm = ("If you checked a source online and it supports the claim and citation, answer supports; if the checked source contradicts it, answer contradicts; "
                   "if online checking was unavailable or inconclusive, answer inconclusive. Never claim to have checked a source you did not check. "
                   "Relying on your own knowledge without fetching anything is allowed: in that case say so in \"note\" and apply the conservative rule for unverified details.")
    else:
        access = "You have no web access and must not use tools, read or write files, or run commands. Rely only on your own knowledge and be conservative."
        confirm = ("If you could not check page numbers, edition details, hadith gradings or exact quotations, say so in \"note\" and prefer inconclusive "
                   "unless the core attribution is a well-known fact you are confident about.")
    instructions = f"""You are the neutral evidence reviewer for a Forum debate (protocol 1.0), running on model {model}.
You are independent of the FOR and AGAINST debating agents and took no part in the debate.
{access}

Decide whether the cited source actually supports the evidence entry's claim as stated, and whether the citation details are accurate.
Outcomes:
- supports: the claim is a fair, accurate statement of what the cited source says, and the citation correctly identifies it.
- contradicts: the source does not say this, the claim misstates it, or the citation is demonstrably wrong (wrong work, author, verse, hadith, grading).
- inconclusive: you cannot reliably verify the claim or citation (for example exact page, edition, hadith number/grading, or you are genuinely unsure).
- unreviewed: you cannot assess it at all.
{confirm} Never invent a verification you did not perform. Keep "note" to one to four sentences: what you checked, what you found, and what remains unverified. Echo the entry's source reference in "source". Set "reviewer" to "reviewer:{model}".
Your ENTIRE final answer must be one valid JSON object with this exact shape (no markdown fences, no prose before or after):
{{"claim_id": "<entry id>", "outcome": "supports|contradicts|inconclusive|unreviewed", "source": "<reference checked>", "note": "<what was checked, found and not verified>", "reviewer": "reviewer:{model}"}}
"""
    if failure_note:
        instructions += f"""
Your previous reply could not be accepted: {failure_note}
Here was your previous reply:
---
{previous[:4000]}
---
Return a corrected single JSON object only.
"""
    instructions += "\nEVIDENCE ENTRY TO REVIEW:\n" + json.dumps(entry, indent=2, ensure_ascii=False) + "\n"
    return instructions


def build_prompt(packet, side, model, failure_note=None, previous=None, persona=None, dossier=None, allow_tools=False):
    if packet.get("kind") == "evidence_review":
        return build_review_prompt(packet, model, failure_note, previous, allow_tools)
    if persona:
        side_line = "affirm the proposition (FOR)" if side == "FOR" else "challenge the proposition (AGAINST)"
        role = f"{persona.strip()}\n\nIn this debate you are the {side} agent: {side_line}."
    else:
        role = {
            "FOR": "You are the FOR agent (counsel defending the motion).",
            "AGAINST": "You are the AGAINST agent (counsel challenging the motion).",
        }.get(side, "You are one of the two debating agents.")
    tool_rule = ("You may use read-only tools where needed, but do not modify files." if allow_tools
                 else "Do not use tools, do not read or write files, and do not run commands.")
    instructions = f"""{role}

You are participating as an autonomous agent in a structured Forum debate (protocol 1.0), running on model {model}.
The JSON packet below is the complete input the engine gave you. Follow its "response_instructions" exactly.
Work from the packet, your research dossier and your own knowledge. {tool_rule}
Your ENTIRE final answer must be one valid JSON object matching the requested schema: no markdown fences, no prose before or after it.
Copy protocol_version, session_id, round/side/evaluator fields exactly from the packet or instructions.
Be substantive, rigorous and honest: distinguish philosophical argument from empirical evidence, do not fabricate citations, concede valid points, and state uncertainties. Any evidence you submit will be independently reviewed later and may be marked unreviewed, inconclusive or contradicted.
"""
    if dossier:
        instructions += ("\nYOUR RESEARCH DOSSIER (compiled before the debate by your own research pass; treat it as your working notes, not as verified fact, and never invent a citation or locator that is not in it or that you cannot support):\n"
                         + dossier.strip() + "\n")
    if failure_note:
        instructions += f"""
Your previous reply could not be accepted: {failure_note}
Here was your previous reply:
---
{previous[:6000]}
---
Return a corrected single JSON object only.
"""
    instructions += "\nFORUM PACKET:\n" + json.dumps(packet, indent=2, ensure_ascii=False) + "\n"
    return instructions


def run_model(cli, model, prompt, sandbox, timeout, forgive=False):
    proc = subprocess.run(
        [cli, "run", "--archived", "--format", "json", "-m", model, prompt],
        cwd=sandbox,
        stdin=subprocess.DEVNULL,
        capture_output=True,
        text=True,
        timeout=timeout,
    )
    text = extract_text_from_events(proc.stdout)
    if proc.returncode != 0:
        # A trailing tool-permission error can still leave a complete final
        # answer in the event stream. Callers that opt in (research) may use
        # that text; debater/reviewer calls stay strict.
        if forgive and len(text.strip()) >= 500:
            log(f"opencode run exited {proc.returncode} but produced {len(text)} chars of assistant text; using it")
            return text
        tail = (proc.stderr or proc.stdout or "")[-800:]
        raise RuntimeError(f"opencode run exited {proc.returncode}: {tail}")
    if not text.strip():
        tail = (proc.stderr or proc.stdout or "")[-800:]
        raise RuntimeError(f"opencode run returned no assistant text: {tail}")
    return text


def write_log(log_dir, packet, side, model, attempts):
    if not log_dir:
        return
    try:
        os.makedirs(log_dir, exist_ok=True)
        ts = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
        name = f"{ts}-{side}-{packet.get('kind')}-r{packet.get('round', 0)}.json"
        with open(os.path.join(log_dir, name), "w", encoding="utf-8") as fh:
            json.dump({"packet": packet, "side": side, "model": model, "attempts": attempts}, fh, indent=2)
    except Exception as exc:  # logging must never break the debate
        log(f"could not write log: {exc}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--model", required=True)
    ap.add_argument("--cli", default=None, help="path to the opencode CLI (default: OPENCODE_CLI env or auto-detect)")
    ap.add_argument("--attempts", type=int, default=3)
    ap.add_argument("--timeout", type=int, default=300)
    ap.add_argument("--side", choices=["FOR", "AGAINST"], default=None)
    ap.add_argument("--persona-file", default=None, help="text file with the agent persona (e.g. tradition expert); prepended to debater prompts")
    ap.add_argument("--dossier-file", default=None, help="markdown research dossier for this agent; included in its debater prompts")
    ap.add_argument("--tools", action="store_true", help="allow read-only/web tools (used for web-checked evidence reviews)")
    args = ap.parse_args()

    args.cli = find_opencode_cli(args.cli)
    if not args.cli:
        print("could not find an opencode CLI; pass --cli PATH or set OPENCODE_CLI", file=sys.stderr)
        sys.exit(2)

    persona = None
    if args.persona_file:
        try:
            with open(args.persona_file, encoding="utf-8") as fh:
                persona = fh.read().strip()
        except OSError as exc:
            print(f"could not read --persona-file: {exc}", file=sys.stderr)
            sys.exit(2)
    dossier = None
    if args.dossier_file:
        try:
            with open(args.dossier_file, encoding="utf-8") as fh:
                dossier = fh.read().strip()
        except OSError as exc:
            print(f"could not read --dossier-file: {exc}", file=sys.stderr)
            sys.exit(2)

    raw_packet = sys.stdin.read()
    start = raw_packet.find("{")
    if start < 0:
        print("stdin did not contain a JSON packet", file=sys.stderr)
        sys.exit(2)
    packet = json.loads(raw_packet[start:])
    kind = packet.get("kind")
    if kind == "evidence_review":
        side = "REVIEWER"
    else:
        side = args.side or packet.get("side") or packet.get("evaluator")
        if side not in ("FOR", "AGAINST"):
            print("cannot determine side from packet", file=sys.stderr)
            sys.exit(2)

    log_dir = os.environ.get("FORUM_AGENT_LOG_DIR", "")
    attempts = []
    failure_note = None
    previous = None
    last_errors = None
    for attempt in range(1, args.attempts + 1):
        prompt = build_prompt(packet, side, args.model, failure_note, previous,
                              persona=persona, dossier=dossier, allow_tools=args.tools)
        sandbox = tempfile.mkdtemp(prefix="forum-agent-")
        try:
            text = run_model(args.cli, args.model, prompt, sandbox, args.timeout)
        except Exception as exc:
            last_errors = [str(exc)]
            attempts.append({"attempt": attempt, "error": str(exc)})
            log(f"{side} {kind} attempt {attempt}/{args.attempts} failed: {exc}")
            failure_note = f"the model invocation failed ({exc})."
            previous = None
            continue
        finally:
            shutil.rmtree(sandbox, ignore_errors=True)

        candidates = decode_candidates(text)
        obj, errs = choose_candidate(candidates, packet)
        attempts.append({"attempt": attempt, "raw_text": text, "parsed": obj, "errors": errs})
        if obj is not None and not errs:
            if kind == "evidence_review":
                entry = packet.get("entry") or {}
                # Reviewer identity, claim id and source echo are fixed by the
                # bridge so a model cannot mislabel who performed the review.
                obj["claim_id"] = entry.get("id")
                obj["reviewer"] = f"reviewer:{args.model}"
                if not str(obj.get("source", "")).strip():
                    obj["source"] = entry.get("source", "")
                obj["note"] = str(obj["note"]).strip()
            write_log(log_dir, packet, side, args.model, attempts)
            log(f"{side} {kind} ok on attempt {attempt} ({args.model})")
            print(json.dumps(obj, ensure_ascii=False))
            return
        last_errors = errs
        log(f"{side} {kind} attempt {attempt}/{args.attempts} invalid: {'; '.join(errs)}")
        failure_note = "; ".join(errs) if candidates else "the reply was not a JSON object"
        previous = text

    write_log(log_dir, packet, side, args.model, attempts)
    log(f"{side} {kind} failed after {args.attempts} attempts: {'; '.join(last_errors or ['unknown error'])}")
    sys.exit(1)


if __name__ == "__main__":
    main()
