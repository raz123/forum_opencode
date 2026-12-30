#!/usr/bin/env python3
"""Local driver: Shia-Sunni expert debates (research -> create -> run).

Usage:
  python3 bin/expert_series.py research [--only ID] [--force] [--workers 4]
  python3 bin/expert_series.py create   [--only ID]
  python3 bin/expert_series.py run      [--only ID]
  python3 bin/expert_series.py all      [--only ID]

Not part of the Go engine. Each expert gets its own web-enabled pre-debate
research dossier; the debate then runs through the normal Forum lifecycle with
the model reviewer (web tools enabled) checking evidence entries.
"""
import argparse
import concurrent.futures
import json
import os
import subprocess
import sys

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
FORUMCTL = os.path.join(REPO, "bin", "forumctl")
SESSIONS = os.path.join(REPO, "sessions")
DEBATES_DIR = os.path.join(REPO, "debates", "shia-sunni")
BRIDGE = os.path.join(REPO, "scripts", "opencode_agent.py")
RESEARCH = os.path.join(REPO, "scripts", "research_dossier.py")
PERSONA = {"Shia": os.path.join(REPO, "prompts", "shia_expert.txt"),
           "Sunni": os.path.join(REPO, "prompts", "sunni_expert.txt")}

# OpenCode Go models (the free opencode/*-free pool was exhausted).
SHIA_MODEL = "opencode-go/muse-ember-1.1"
SUNNI_MODEL = "opencode-go/qwen3.8-flash"
REVIEWER_MODEL = "opencode-go/glm-5.3-flash"

COMMON = (
    "This is a Shia-Sunni expert debate run through the Forum protocol. Two tradition-grounded expert agents debate: "
    "the Shia expert argues from the Twelver Shia scholarly tradition using its principal works; the Sunni expert argues "
    "from mainstream Sunni scholarship using its principal works. Each expert prepared its own research dossier of top "
    "primary works before round 1 (unverified model-compiled research notes, supplied to that expert by the runner). "
    "Use the dossier for precise citations, but never treat an unverified locator as established; write "
    "UNVERIFIABLE-BY-ME where you cannot support a detail. Argue the strongest, accurate case of your assigned side and "
    "tradition; represent both traditions and their internal diversity fairly; engage the opponent's actual arguments. "
    "Cite sources precisely (author, title and locator; Quran verse; hadith collection, number and grading where known). "
    "Do not fabricate citations, hadith gradings, historical reports or URLs. Respectful academic and intra-Muslim "
    "register: no takfir, sectarian slurs, abuse or glorification of violence. Every evidence entry will be checked by "
    "an independent neutral reviewer with web access; entries marked unreviewed or inconclusive are not established fact. "
    "Claim-accuracy audit (required): from round 2 onward, open your 'rebuttal' with an audit of the opponent's "
    "previous-round evidence. Pick the most load-bearing entries by id and, citing each id, state what it claims and "
    "cites, whether the source actually says that and whether the citation details are accurate, and label each VALID, "
    "MISSTATED, WRONG-SOURCE, UNVERIFIABLE-BY-ME or CONTESTED-INTERPRETATION; state the correction or endorsement you "
    "request. In your next round, answer every audit point the opponent raised about your own evidence point by point, "
    "with a concession or a reasoned rebuttal. Debate mechanics: 5 rounds maximum, balanced rubric (evidence 40%, logic "
    "30%, rebuttal 20%, intellectual honesty 10%). Set request_end true only if you believe the debate has reached a fair "
    "conclusion from round 2 onward; early termination requires both sides to request it. In the ballot phase you are an "
    "independent evaluator of both cases: score both sides 0-10 on each criterion and vote FOR, AGAINST or TIE. In the "
    "ratification phase respond to the preliminary verdict."
)

DEBATES = [
    {
        "id": "shia-sunni-occultation",
        "motion": "The Twelfth Imam, Muhammad ibn al-Hasan al-Askari, was born and remains alive in occultation.",
        "scope": (
            "Whether the Twelfth Imam of the Twelver Shia tradition, Muhammad ibn al-Hasan al-Askari (born 255 AH / 868 CE "
            "in Samarra), was born and remains alive in occultation (ghayba). The debate covers the Twelver doctrines of "
            "the Minor Occultation (260-329 AH) and the Major Occultation, the historical evidence for his birth and "
            "concealment, and the Sunni objections and alternative expectations of the Mahdi. It is not about the general "
            "Sunni doctrine that a Mahdi will appear, except as it bears on the Twelver claim."
        ),
        "definitions": [
            "Twelfth Imam: in Twelver Shia belief, Muhammad ibn al-Hasan al-Askari, son of Imam al-Hasan al-Askari (the eleventh Imam), the final Imam and Mahdi.",
            "Occultation (ghayba): the concealment of the Twelfth Imam from public view, with the Minor Occultation (260-329 AH) during which he was represented by four deputies, followed by the Major Occultation until his return.",
            "Mahdi: the eschatological guided one who will restore justice. Both traditions affirm him, but they differ over his identity.",
            "Samarra: the city where the eleventh Imam lived and where the Twelfth Imam is believed to have been born.",
        ],
        "for": "Affirms the motion: the Twelfth Imam was born in 255 AH in Samarra, was concealed after the death of his father in 260 AH, and remains alive in occultation. Defends the Twelver doctrine and its evidence from Imami hadith and classical scholars.",
        "against": "Denies the motion: the claim that al-Hasan al-Askari left a son who was born, concealed soon after and remains alive in occultation is not established. Challenges the Twelver historical reports and presents the Sunni understanding of the Mahdi.",
        "shia_side": "FOR",
        "focus": {
            "Shia": "the Twelver evidence for the birth and occultation of Muhammad ibn al-Hasan al-Askari: Kitab al-Irshad by al-Mufid, al-Kafi (Kitab al-Hujja), Kitab al-Ghayba by al-Nu'mani and Kitab al-Ghayba by al-Tusi, Kamal al-Din wa Tamam al-Ni'ma by al-Saduq, Ithbat al-Hudat, Bihar al-Anwar, the four deputies, and answers to objections about a hidden child.",
            "Sunni": "the Sunni critique of the Twelver claim (Ibn Taymiyya's Minhaj al-Sunna, Ibn Khaldun's Muqaddima on the Mahdi reports, al-Dhahabi), the classical Sunni Mahdi hadiths (Sunan Abi Dawud, Jami' al-Tirmidhi, Musnad Ahmad) and what they establish about the Mahdi's identity, and historical reports on the household of Imam al-Hasan al-Askari (al-Tabari, al-Mas'udi, Ibn Kathir's al-Bidaya wa'l-Nihaya).",
        },
    },
    {
        "id": "shia-sunni-purification-verse",
        "motion": "The verse of purification (Q 33:33) establishes the infallibility (isma) of the Ahl al-Bayt.",
        "scope": (
            "Whether Quran 33:33 ('Indeed, Allah desires to remove from you all impurity, O Ahl al-Bayt, and purify you "
            "completely') establishes the infallibility (isma) of the Ahl al-Bayt, as Twelver Shia exegesis argues for the "
            "Ahl al-Kisa (Ali, Fatima, Hasan, Husayn) and the Imams, or whether it establishes only purity, honour and a "
            "special station for the Prophet's household without proving infallibility (the mainstream Sunni reading, which "
            "also discusses the verse's context among the Prophet's wives). The debate covers the verse's context, the "
            "hadith of the cloak (Hadith al-Kisa) and the tafsir traditions on both sides. It is not about the general "
            "doctrine of Imamate except as infallibility bears on it."
        ),
        "definitions": [
            "Verse of purification (Ayat al-Tathir): Quran 33:33.",
            "Ahl al-Bayt: the Prophet's household, with Ahl al-Kisa referring to Ali, Fatima, Hasan and Husayn, and Twelver Shia extending the term to the Imams.",
            "Infallibility (isma): divine protection from sin and error in matters of religion, held by Twelver Shia for the prophets and Imams.",
            "Hadith al-Kisa: the report that the Prophet gathered Ali, Fatima, Hasan and Husayn under a cloak and recited Q 33:33.",
        ],
        "for": "Affirms the motion: Q 33:33, in its revealed context and as explained by the Prophet, establishes the purity and infallibility of the Ahl al-Bayt and supports the Imamate. Cites the verse, Hadith al-Kisa and Imami tafsir.",
        "against": "Denies the motion: Q 33:33 affirms the purity and honour of the Prophet's household but does not establish infallibility in the sense taught by Twelver Shia. Presents Sunni readings of the verse, its context and the hadith.",
        "shia_side": "FOR",
        "focus": {
            "Shia": "Imami tafsir and theology on Q 33:33 and isma: al-Tibyan by al-Tusi, Majma' al-Bayan by al-Tabrisi, al-Mizan by al-Tabataba'i, Tafsir al-Qummi, Tafsir al-Ayyashi, al-Kafi (Kitab al-Hujja), Hadith al-Kisa in Shia sources, Bihar al-Anwar, and the theological argument from the verse to isma.",
            "Sunni": "Sunni tafsir and hadith on Q 33:33: Tafsir al-Tabari, al-Qurtubi, al-Razi (Mafatih al-Ghayb), Ibn Kathir, al-Zamakhshari, the Ahl al-Kisa hadiths in Sahih Muslim and Musnad Ahmad, discussions of the wives' context and the meaning of tathir, and the Sunni doctrine of isma for prophets (al-Nawawi, Ibn Hajar, al-Razi, Ibn Taymiyya).",
        },
    },
    {
        "id": "shia-sunni-saqifa",
        "motion": "The election of Abu Bakr at Saqifa established a legitimate caliphate.",
        "scope": (
            "Whether the selection of Abu Bakr al-Siddiq as the first caliph at the Saqifa of Banu Sa'ida after the "
            "Prophet's death was a legitimate assumption of the caliphate or a usurpation of Ali ibn Abi Talib's right. "
            "The debate weighs the reports of the Saqifa meeting and of Ali's pledge (bay'a) later, the Quranic and hadith "
            "evidence for consultation (shura), consensus (ijma') and the status of Ahl al-Bayt, and the conflicting "
            "historical accounts. It is not about the personal merits of Abu Bakr or Ali as individual believers, except "
            "as the reports bear on the legitimacy question."
        ),
        "definitions": [
            "Saqifa: the roofed meeting place of the Banu Sa'ida in Medina where Ansar and Muhajirun gathered after the Prophet's death and chose Abu Bakr as caliph.",
            "Caliphate (khilafa): the office of successor to the Prophet as head of the Muslim community.",
            "Bay'a: the oath of allegiance given to a caliph.",
            "Shura: consultation, invoked in discussions of choosing a leader (Q 42:38, Q 3:159).",
        ],
        "for": "Affirms the motion: the election at Saqifa, involving leading Companions and followed by the bay'a of the community including Ali, was a valid exercise of shura and established a legitimate caliphate.",
        "against": "Denies the motion: the Saqifa meeting was a hasty gathering of a faction that excluded Ahl al-Bayt, and the caliphate rightfully belonged to Ali ibn Abi Talib by designation. The bay'a was obtained under circumstances that do not establish legitimacy.",
        "shia_side": "AGAINST",
        "focus": {
            "Shia": "the Imami account of Saqifa and the caliphate: al-Irshad by al-Mufid, Nahj al-Balagha, al-Ihtijaj by al-Tabarsi, Bihar al-Anwar, al-Milal wa'l-Nihal by al-Shahrastani, and Imami arguments on nass, Ahl al-Bayt and the meaning of shura, including the reports of Ali's bay'a and their interpretation.",
            "Sunni": "the Sunni account of Saqifa and legitimacy: Sahih al-Bukhari and Sahih Muslim (reports on the Ansar and Muhajirun, Abu Bakr's selection and Ali's bay'a), Tarikh al-Tabari (events of 11 AH), al-Bidaya wa'l-Nihaya by Ibn Kathir, classical works on the caliphate, and Ash'ari/Maturidi discussions of the caliphate, ijma' and shura, plus Sunni responses to the Shia objections.",
        },
    },
    {
        "id": "shia-sunni-muta",
        "motion": "Temporary marriage (mut'a) is permissible in Islamic law.",
        "scope": (
            "Whether temporary marriage (mut'a, also called nikah al-mut'a) is permissible in Islamic law. The debate "
            "covers Quran 4:24 and its interpretation, the reports that the Prophet permitted mut'a and that Umar "
            "prohibited it, the Shia juristic case for its continued permissibility and the Sunni case for its "
            "prohibition, and the juristic conditions and objections on both sides. It is not about the social or "
            "public-health consequences of mut'a except as the parties argue they bear on the legal question."
        ),
        "definitions": [
            "Mut'a: a marriage contract concluded for a specified period in exchange for a specified payment, ending at the end of the term without divorce.",
            "Nikah al-mut'a: another name for temporary marriage.",
            "Abrogation (naskh): the later repeal of an earlier ruling. Sunnis hold that the Prophet prohibited mut'a before his death, while Shia hold that its permissibility was not abrogated and that Umar's ban was not a Prophetic ruling.",
        ],
        "for": "Affirms the motion: mut'a is a legitimate marriage contract permitted by the Quran (4:24), practised in the Prophet's time and never abrogated. Umar's prohibition was a human ruling that Shia jurisprudence rejects. Sets out the Imami legal case.",
        "against": "Denies the motion: the permissibility of mut'a was abrogated by the Prophet, as the authentic hadiths show, and the schools of law agree on its prohibition. Answers the Shia reading of Q 4:24 and the reports about Umar.",
        "shia_side": "FOR",
        "focus": {
            "Shia": "the Imami fiqh case for mut'a: al-Kafi (Kitab al-Nikah), Tahdhib al-Ahkam, al-Istibsar, Man la yahduruhu al-Faqih, Q 4:24, Imami tafsir (al-Tibyan, Majma' al-Bayan, al-Mizan), Shara'i al-Islam by al-Muhaqqiq al-Hilli, Jawahir al-Kalam, al-Urwa al-Wuthqa and modern Shia jurists, the report that Umar banned mut'a, and responses to the abrogation hadiths.",
            "Sunni": "the Sunni case against mut'a: the hadiths in Sahih al-Bukhari and Sahih Muslim on its prohibition (at Khaybar, at Awtas and on the Day of Fath), Sunan Abi Dawud, Jami' al-Tirmidhi, Sunan Ibn Majah, al-Mughni by Ibn Qudama, Bidayat al-Mujtahid by Ibn Rushd, al-Majmu' by al-Nawawi, Tafsir al-Qurtubi, al-Tabari and al-Razi on Q 4:24, and the reports about Umar's prohibition and Ibn Abbas.",
        },
    },
]


def dossier_path(d, side):
    return os.path.join(DEBATES_DIR, d["id"], "dossiers", side.lower() + ".md")


def agents_path(d):
    return os.path.join(REPO, "bin", "agents.%s.json" % d["id"])


def model_for(d, side):
    side_trad = "Shia" if d["shia_side"] == side else "Sunni"
    return SHIA_MODEL if side_trad == "Shia" else SUNNI_MODEL


def trad_for(d, side):
    return "Shia" if d["shia_side"] == side else "Sunni"


def instructions_for(d):
    shia_agent = "FOR" if d["shia_side"] == "FOR" else "AGAINST"
    sunni_agent = "AGAINST" if shia_agent == "FOR" else "FOR"
    mapping = ("In this debate the Shia expert is the %s agent and the Sunni expert is the %s agent."
               % (shia_agent, sunni_agent))
    return COMMON + " " + mapping


def write_agents_config(d):
    cfg = {}
    for side in ("FOR", "AGAINST"):
        trad = trad_for(d, side)
        model = model_for(d, side)
        cfg[side] = {
            "provider": "command",
            "model": model,
            "command": [
                "python3", BRIDGE, "--model", model, "--side", side,
                "--persona-file", PERSONA[trad],
                "--dossier-file", dossier_path(d, trad),
                "--timeout", "600",
            ],
            "timeout_seconds": 660,
        }
    cfg["REVIEWER"] = {
        "provider": "command",
        "model": REVIEWER_MODEL,
        "command": ["python3", BRIDGE, "--model", REVIEWER_MODEL, "--tools", "--timeout", "360"],
        "timeout_seconds": 420,
    }
    with open(agents_path(d), "w", encoding="utf-8") as fh:
        json.dump(cfg, fh, indent=2)
        fh.write("\n")
    return cfg


def run_research_one(d, trad):
    out = dossier_path(d, trad)
    if os.path.exists(out) and os.path.getsize(out) > 300 and not d.get("_force"):
        return "%s %s: exists (%d bytes)" % (d["id"], trad, os.path.getsize(out))
    cmd = [
        "python3", RESEARCH,
        "--tradition", trad,
        "--persona-file", PERSONA[trad],
        "--motion", d["motion"],
        "--scope", d["scope"],
        "--focus", d["focus"][trad],
        "--model", SHIA_MODEL if trad == "Shia" else SUNNI_MODEL,
        "--out", out,
        "--timeout", "600",
    ]
    r = subprocess.run(cmd, capture_output=True, text=True)
    tail = (r.stderr or "").strip().splitlines()[-1:] or [""]
    if r.returncode != 0:
        return "RESEARCH FAILED %s %s: %s" % (d["id"], trad, " | ".join((r.stderr or "").strip().splitlines()[-3:]))
    return "%s %s: %s" % (d["id"], trad, tail[0])


def cmd_research(selected, args):
    tasks = []
    with concurrent.futures.ThreadPoolExecutor(max_workers=args.workers) as ex:
        for d in selected:
            for trad in ("Shia", "Sunni"):
                tasks.append(ex.submit(run_research_one, d, trad))
        ok = True
        for t in concurrent.futures.as_completed(tasks):
            msg = t.result()
            print(msg, flush=True)
            if msg.startswith("RESEARCH FAILED"):
                ok = False
        return ok


def cmd_create(selected, args):
    for d in selected:
        write_agents_config(d)
        sdir = os.path.join(SESSIONS, d["id"])
        if os.path.isdir(sdir):
            print("exists:", d["id"])
            continue
        cmd = [
            FORUMCTL, "--sessions", SESSIONS, "create",
            "--id", d["id"],
            "--motion", d["motion"],
            "--scope", d["scope"],
            "--defs", ";".join(d["definitions"]),
            "--for-position", d["for"],
            "--against-position", d["against"],
            "--rounds", "5",
            "--rubric", "balanced",
            "--instructions", instructions_for(d),
            "--for-provider", "opencode-command", "--for-model", model_for(d, "FOR"),
            "--against-provider", "opencode-command", "--against-model", model_for(d, "AGAINST"),
        ]
        r = subprocess.run(cmd, capture_output=True, text=True)
        if r.returncode != 0:
            print("create %s FAILED:\n%s\n%s" % (d["id"], r.stdout, r.stderr), file=sys.stderr)
            return False
        print(r.stdout.strip().splitlines()[0], flush=True)
    return True


def summary(d):
    st = json.load(open(os.path.join(SESSIONS, d["id"], "state.json"), encoding="utf-8"))
    v = st.get("verdict") or {}
    led = st.get("evidence_ledger") or {}
    outcomes = {}
    for e in (led.get("entries") or []):
        o = (e.get("review") or {}).get("outcome") or "none"
        outcomes[o] = outcomes.get(o, 0) + 1
    return {
        "session": d["id"], "phase": st["phase"], "rounds": len(st.get("transcript") or []),
        "winner": v.get("winner"), "basis": v.get("basis"), "scores": v.get("average_scores"),
        "votes": v.get("votes"), "outcome": st.get("final_outcome"), "evidence": outcomes,
    }


def cmd_run(selected, args):
    log_root = os.environ.get("FORUM_AGENT_LOG_ROOT", "")
    for d in selected:
        env = dict(os.environ)
        if log_root:
            env["FORUM_AGENT_LOG_DIR"] = os.path.join(log_root, d["id"])
        cmd = [FORUMCTL, "--sessions", SESSIONS, "run", d["id"], "--agents", agents_path(d)]
        r = subprocess.run(cmd, capture_output=True, text=True, env=env)
        if r.returncode != 0:
            print("run %s FAILED (rc=%d):\n%s" % (d["id"], r.returncode, (r.stderr or "").strip()[-3000:]), file=sys.stderr)
            return False
        print(json.dumps(summary(d), ensure_ascii=False), flush=True)
    return True


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("action", choices=["research", "create", "run", "all", "list"])
    ap.add_argument("--only", default=None)
    ap.add_argument("--force", action="store_true")
    ap.add_argument("--workers", type=int, default=4)
    args = ap.parse_args()
    selected = [d for d in DEBATES if not args.only or d["id"] == args.only]
    if args.action == "list":
        for d in DEBATES:
            print(d["id"], "|", d["motion"])
        return
    if args.force:
        for d in selected:
            d["_force"] = True
    if args.action in ("research", "all"):
        if not cmd_research(selected, args):
            sys.exit(1)
    if args.action in ("create", "all"):
        if not cmd_create(selected, args):
            sys.exit(1)
    if args.action in ("run", "all"):
        if not cmd_run(selected, args):
            sys.exit(1)


if __name__ == "__main__":
    main()
