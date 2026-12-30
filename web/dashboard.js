/* Forum dashboard — lightweight vanilla JavaScript, no framework. */
(function () {
  "use strict";

  const SIDES = ["FOR", "AGAINST"];
  const CRITERIA = [
    ["evidence", "Evidence"],
    ["logic", "Logic"],
    ["rebuttal", "Rebuttal"],
    ["intellectual_honesty", "Intellectual honesty"],
  ];
  const PHASE_STEPS = [
    ["CREATED", "Created"],
    ["ROUNDS", "Rounds"],
    ["DEBATE_CLOSED", "Debate closed"],
    ["EVIDENCE_REVIEW", "Evidence review"],
    ["BALLOT", "Ballot"],
    ["PRELIMINARY_VERDICT", "Preliminary verdict"],
    ["RATIFICATION", "Ratification"],
    ["COMPLETE", "Complete"],
  ];

  const app = {
    sessions: [],
    current: null,
    currentId: null,
    config: { auto_run: false },
    busy: false,
    timer: null,
    autoPaused: false,
    autoAbort: null,
  };

  function saveAutoPaused() {
    try {
      localStorage.setItem("forum.autoPaused", app.autoPaused ? "1" : "0");
    } catch (e) {
      /* storage may be unavailable (private mode); pause still works in memory */
    }
  }

  const $ = (sel, root) => (root || document).querySelector(sel);

  function esc(v) {
    return String(v === null || v === undefined ? "" : v).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  function isRoundPhase(p) {
    return /^ROUND_\d\d$/.test(String(p || ""));
  }
  function roundOf(p) {
    return Number(String(p).slice(6));
  }
  function phaseLabel(p) {
    if (isRoundPhase(p)) return "Round " + roundOf(p);
    return {
      CREATED: "Created (not started)",
      DEBATE_CLOSED: "Debate closed",
      EVIDENCE_REVIEW: "Evidence review",
      BALLOT: "Independent ballot",
      PRELIMINARY_VERDICT: "Preliminary verdict",
      RATIFICATION: "Ratification",
      COMPLETE: "Complete",
    }[p] || String(p);
  }
  function phaseStep(p) {
    if (isRoundPhase(p)) return "ROUNDS";
    return p;
  }
  function weighted(sc, w) {
    if (!sc) return 0;
    const raw = (sc.evidence || 0) * w.evidence + (sc.logic || 0) * w.logic +
      (sc.rebuttal || 0) * w.rebuttal + (sc.intellectual_honesty || 0) * w.intellectual_honesty;
    return Math.round(raw * 10 * 100) / 100;
  }
  function fmt(n) {
    return (Math.round(Number(n) * 100) / 100).toFixed(2);
  }
  function clone(v) {
    return JSON.parse(JSON.stringify(v));
  }

  async function api(path, opts) {
    const res = await fetch(path, opts || {});
    const text = await res.text();
    let data = null;
    try {
      data = text ? JSON.parse(text) : null;
    } catch (e) {
      data = text;
    }
    if (!res.ok) {
      throw new Error((data && data.error) || ("HTTP " + res.status));
    }
    return data;
  }

  let toastTimer = null;
  function toast(msg, isError) {
    const el = $("#toast");
    el.textContent = msg;
    el.className = "toast show" + (isError ? " error" : "");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      el.className = "toast";
    }, isError ? 6000 : 3000);
  }

  async function refreshAll(preferredId) {
    app.sessions = await api("/api/sessions");
    if (preferredId) app.currentId = preferredId;
    if (app.currentId && app.sessions.some(function (s) { return s.session_id === app.currentId; })) {
      await loadCurrent();
    } else if (app.sessions.length) {
      app.currentId = app.sessions[0].session_id;
      await loadCurrent();
    } else {
      app.currentId = null;
      app.current = null;
      renderSidebar();
      renderMain();
      return;
    }
    renderSidebar();
  }

  async function loadCurrent() {
    if (!app.currentId) return;
    app.current = await api("/api/sessions/" + encodeURIComponent(app.currentId));
    renderMain();
  }

  async function openSession(id) {
    app.currentId = id;
    renderSidebar();
    try {
      await loadCurrent();
    } catch (e) {
      toast(e.message, true);
    }
  }

  function renderSidebar() {
    const list = $("#session-list");
    $("#session-count").textContent = String(app.sessions.length);
    if (!app.sessions.length) {
      list.innerHTML = '<li class="hint">No sessions yet. Create one below.</li>';
      return;
    }
    list.innerHTML = app.sessions.map(function (s) {
      const active = s.session_id === app.currentId ? " active" : "";
      const outcome = s.final_outcome ? " · " + s.final_outcome : "";
      return '<li><button type="button" class="session-item' + active + '" data-session="' + esc(s.session_id) + '">' +
        '<span class="s-motion">' + esc(s.motion) + '</span>' +
        '<span class="s-meta">' + esc(phaseLabel(s.phase)) + " · " + esc(s.session_id) + esc(outcome) + '</span>' +
        '</button></li>';
    }).join("");
  }

  function agentName(cfg, side) {
    const a = cfg.agents && cfg.agents[side];
    if (a && a.provider) return a.provider + (a.model ? ":" + a.model : "");
    return "manual / operator-controlled";
  }

  function currentTranscript(state) {
    const round = isRoundPhase(state.phase) ? roundOf(state.phase) : state.current_round;
    return (state.transcript || []).find(function (t) { return t.round === round; }) || null;
  }

  function renderSteps(phase) {
    const active = phaseStep(phase);
    const activeIdx = PHASE_STEPS.findIndex(function (s) { return s[0] === active; });
    return '<div class="steps">' + PHASE_STEPS.map(function (s, i) {
      let cls = "step";
      if (i < activeIdx) cls += " done";
      if (i === activeIdx) cls += " active";
      return (i > 0 ? '<span class="step-arrow">→</span>' : "") + '<span class="' + cls + '">' + esc(s[1]) + "</span>";
    }).join("") + "</div>";
  }

  function renderHero(cur) {
    const cfg = cur.config;
    const st = cur.state;
    const defs = (cfg.definitions || []).filter(Boolean);
    const defsHtml = defs.length ? "<ul style=\"margin:0;padding-left:1.1rem\">" + defs.map(function (d) { return "<li>" + esc(d) + "</li>"; }).join("") + "</ul>" : "—";
    return '<section class="card hero">' +
      '<div class="badge-row">' +
        '<span class="badge phase">' + esc(phaseLabel(st.phase)) + "</span>" +
        '<span class="badge">Round ' + esc(st.current_round) + " / " + esc(cfg.max_rounds) + "</span>" +
        '<span class="badge">' + esc(cfg.rubric) + " rubric</span>" +
        '<span class="badge">' + esc(cfg.session_id) + "</span>" +
        (st.ended_early ? '<span class="badge warn">ended early by mutual request</span>' : "") +
      "</div>" +
      '<h2 class="motion">' + esc(cfg.motion) + "</h2>" +
      '<div class="meta-grid">' +
        '<div><div class="meta-label">Scope</div><div class="meta-value">' + esc(cfg.scope || "—") + "</div></div>" +
        '<div><div class="meta-label">Definitions</div><div class="meta-value">' + defsHtml + "</div></div>" +
        (cfg.special_instructions ? '<div><div class="meta-label">Special instructions</div><div class="meta-value">' + esc(cfg.special_instructions) + "</div></div>" : "") +
      "</div>" +
      '<div class="positions">' +
        '<div class="position for"><span class="badge for">FOR</span><p>' + esc(cfg.for_position) + '</p><span class="agent-id">Agent: ' + esc(agentName(cfg, "FOR")) + "</span></div>" +
        '<div class="position against"><span class="badge against">AGAINST</span><p>' + esc(cfg.against_position) + '</p><span class="agent-id">Agent: ' + esc(agentName(cfg, "AGAINST")) + "</span></div>" +
      "</div>" +
      renderSteps(st.phase) +
    "</section>";
  }

  function renderControls(cur) {
    const st = cur.state;
    const ledger = st.evidence_ledger || { entries: [] };
    const pending = (ledger.entries || []).filter(function (e) { return !e.review; }).length;
    const phase = st.phase;
    const id = cur.config.session_id;
    let advanceLabel = "";
    let advanceAction = "advance";
    let advanceDisabled = false;
    let note = "";

    if (phase === "CREATED") {
      advanceLabel = "Start debate (open round 1)";
    } else if (isRoundPhase(phase)) {
      advanceLabel = "Advance round";
      const tr = currentTranscript(st);
      const ready = tr && tr.submissions && tr.submissions.FOR && tr.submissions.AGAINST;
      advanceDisabled = !ready;
      if (!ready) note = "Both sides must submit for this round before it can advance. A failed agent call never advances the debate.";
    } else if (phase === "DEBATE_CLOSED") {
      advanceLabel = "Open evidence review";
    } else if (phase === "EVIDENCE_REVIEW") {
      advanceLabel = "Finalize evidence & open ballots";
      advanceAction = "finalize";
      advanceDisabled = pending > 0;
      if (pending > 0) note = pending + " evidence entr" + (pending === 1 ? "y is" : "ies are") + " still awaiting a review above.";
      else note = "All evidence has an explicit review. Finalizing freezes the ledger and opens voting.";
    } else if (phase === "BALLOT") {
      const n = Object.keys(st.ballots || {}).length;
      note = "Waiting for independent ballots (" + n + " of 2 received). Ballots stay blind until both exist.";
    } else if (phase === "PRELIMINARY_VERDICT") {
      advanceLabel = "Open ratification";
    } else if (phase === "RATIFICATION") {
      const n = Object.keys(st.ratifications || {}).length;
      note = "Waiting for ratification responses (" + n + " of 2 received).";
    } else if (phase === "COMPLETE") {
      note = "This debate is complete. Its full record is preserved below and in the exports.";
    }

    let html = '<section class="card controls"><div class="section-head"><h2>Controls</h2><span class="sub">Manual operator mode — every action is persisted</span></div><div class="btn-row">';
    if (advanceLabel) {
      html += '<button type="button" class="btn primary" data-action="' + advanceAction + '"' + (advanceDisabled ? " disabled" : "") + ">" + esc(advanceLabel) + "</button>";
    }
    if (app.config.auto_run && phase !== "COMPLETE") {
      if (app.autoPaused) {
        html += '<button type="button" class="btn" data-action="resume-auto">Resume automation</button>';
        note = (note ? note + " " : "") + "Automation is paused. Manual controls remain fully available; no automated step will start until you resume.";
      } else {
        html += '<button type="button" class="btn" data-action="run" data-step="complete">Auto-run to completion</button>';
        if (isRoundPhase(phase)) html += '<button type="button" class="btn" data-action="run" data-step="round">Run this round</button>';
        if (phase === "EVIDENCE_REVIEW") html += '<button type="button" class="btn" data-action="run" data-step="evidence">Run evidence review</button>';
        if (phase === "BALLOT") html += '<button type="button" class="btn" data-action="run" data-step="ballots">Run ballots</button>';
        if (phase === "RATIFICATION") html += '<button type="button" class="btn" data-action="run" data-step="ratification">Run ratification</button>';
        html += '<button type="button" class="btn ghost" data-action="pause-auto">Pause automation</button>';
      }
    }
    html += '<a class="btn" href="/api/sessions/' + encodeURIComponent(id) + '/export?format=md" download>Export transcript (.md)</a>' +
      '<a class="btn" href="/api/sessions/' + encodeURIComponent(id) + '/export?format=json" download>Export JSON</a>' +
      "</div>" + (note ? '<p class="control-note">' + esc(note) + "</p>" : "") + "</section>";
    return html;
  }

  function renderRounds(cur) {
    const st = cur.state;
    const rounds = (st.transcript || []).slice().sort(function (a, b) { return a.round - b.round; });
    if (!rounds.length) {
      return '<section class="card"><h2>Debate transcript</h2><p class="placeholder">The debate has not started. Start it to open round 1.</p></section>';
    }
    const body = rounds.map(function (tr) {
      const complete = tr.submissions && tr.submissions.FOR && tr.submissions.AGAINST;
      const turns = SIDES.map(function (side) {
        const cls = side.toLowerCase();
        const stored = tr.submissions && tr.submissions[side];
        if (!stored) {
          return '<div class="turn ' + cls + '"><div class="turn-head"><span class="badge ' + cls + '">' + side + '</span></div><div class="turn-placeholder">Awaiting submission…</div></div>';
        }
        const sub = stored.submission || {};
        let inner = "";
        inner += '<div class="label">Argument</div><p>' + esc(sub.argument || "") + "</p>";
        if (sub.rebuttal) inner += '<div class="label">Rebuttal</div><p>' + esc(sub.rebuttal) + "</p>";
        if (sub.evidence && sub.evidence.length) {
          inner += '<div class="label">Evidence proposed</div><ul>' + sub.evidence.map(function (ev) {
            return "<li><strong>" + esc(ev.id) + "</strong> (" + esc(ev.evidence_type) + "): " + esc(ev.claim) + " — <span class=\"evidence-source\">" + esc(ev.source) + "</span></li>";
          }).join("") + "</ul>";
        }
        const lists = [
          ["Concessions", sub.concessions],
          ["Questions", sub.questions],
          ["Uncertainties", sub.uncertainties],
          ["Suggested improvements", sub.improvements],
        ];
        lists.forEach(function (pair) {
          if (pair[1] && pair[1].length) {
            inner += '<div class="label">' + esc(pair[0]) + "</div><ul>" + pair[1].map(function (x) { return "<li>" + esc(x) + "</li>"; }).join("") + "</ul>";
          }
        });
        inner += "<details><summary>Inspect stored submission (original payload)</summary><pre class=\"code\">" +
          esc(JSON.stringify({ submitted_at: stored.submitted_at, raw: stored.raw !== undefined ? stored.raw : sub }, null, 2)) + "</pre></details>";
        return '<div class="turn ' + cls + '"><div class="turn-head"><span class="badge ' + cls + '">' + side + '</span>' +
          (sub.request_end ? '<span class="badge warn">requested end</span>' : "") + "</div>" +
          '<div class="turn-body">' + inner + "</div></div>";
      }).join("");
      return '<article class="round-card"><div class="round-head"><h3>Round ' + esc(tr.round) + '</h3><span class="round-meta">' +
        (complete ? "Both submissions received" : "In progress") + (tr.closed_at ? " · closed " + esc(tr.closed_at) : "") +
        '</span></div><div class="round-grid">' + turns + "</div></article>";
    }).join("");
    return '<section class="card"><div class="section-head"><h2>Debate transcript</h2><span class="sub">Blind simultaneous rounds; each side sees the opponent only one round later</span></div>' + body + "</section>";
  }

  function outcomeBadge(outcome) {
    const cls = { supports: "ok", contradicts: "bad", inconclusive: "warn", unreviewed: "warn" }[outcome] || "warn";
    return '<span class="badge ' + cls + '">' + esc(outcome || "pending") + "</span>";
  }

  function renderEvidence(cur) {
    const st = cur.state;
    const ledger = st.evidence_ledger || { entries: [], finalized: false };
    const entries = ledger.entries || [];
    const canReview = st.phase === "EVIDENCE_REVIEW" && !ledger.finalized;
    const pending = entries.filter(function (e) { return !e.review; }).length;
    let status = ledger.finalized
      ? '<span class="badge ok">finalized &amp; frozen</span>'
      : (canReview ? '<span class="badge warn">' + pending + " pending review</span>" : '<span class="badge">not started</span>');
    let body = "";
    if (!entries.length) {
      body = '<p class="placeholder">No evidence was proposed in this debate.</p>';
    } else {
      body = entries.map(function (ev) {
        const sideCls = String(ev.side || "").toLowerCase();
        let reviewBlock = "";
        if (ev.review) {
          reviewBlock = '<div class="review-box"><div class="review-title">' + outcomeBadge(ev.review.outcome) +
            " reviewed by " + esc(ev.review.reviewer || "operator") + (ev.review.reviewed_at ? " · " + esc(ev.review.reviewed_at) : "") + "</div>" +
            "<div>" + esc(ev.review.note) + '</div><div class="evidence-source">Source checked: ' + esc(ev.review.source) + "</div></div>";
        } else {
          reviewBlock = '<div class="review-box"><span class="badge warn">pending review</span> — this claim is not verified and must not be treated as established fact.</div>';
        }
        let form = "";
        if (canReview && !ev.review) {
          form = '<form class="review-form" data-claim="' + esc(ev.id) + '">' +
            '<label>Outcome<select name="outcome">' +
              ["supports", "contradicts", "inconclusive", "unreviewed"].map(function (o) { return '<option value="' + o + '">' + o + "</option>"; }).join("") +
            "</select></label>" +
            '<label>Exact source reference<input type="text" name="source" required value="' + esc(ev.source) + '"></label>' +
            '<label>Verification note<input type="text" name="note" required placeholder="Explain what was checked and any uncertainty"></label>' +
            '<label>Reviewer<input type="text" name="reviewer" required value="operator"></label>' +
            '<button type="submit" class="btn small primary">Record review</button></form>';
        }
        return '<div class="evidence-item"><div class="evidence-top"><span class="badge ' + sideCls + '">' + esc(ev.side) + "</span>" +
          '<span class="badge">' + esc(ev.id) + '</span><span class="badge">round ' + esc(ev.round) + '</span><span class="badge">' + esc(ev.evidence_type) + "</span></div>" +
          '<div class="evidence-claim">' + esc(ev.claim) + "</div>" +
          '<div class="evidence-source">' + esc(ev.source) + "</div>" + reviewBlock + form + "</div>";
      }).join("");
    }
    return '<section class="card"><div class="section-head"><h2>Evidence ledger &amp; review</h2>' + status + "</div>" +
      '<p class="control-note" style="margin-bottom:0.7rem">Evidence is reviewed independently of the debating agents; reviewers may not be FOR or AGAINST. The ledger must be finalized before any ballot.</p>' +
      body + "</section>";
  }

  function renderBallots(cur) {
    const cfg = cur.config;
    const st = cur.state;
    const w = cfg.weights;
    const keys = SIDES.filter(function (sd) { return st.ballots && st.ballots[sd]; });
    let html = '<section class="card"><div class="section-head"><h2>Independent ballots &amp; verdict</h2><span class="sub">Both ballots are committed before either is revealed</span></div>';
    if (!keys.length) {
      html += '<p class="placeholder">No ballots yet. Ballots are cast only after evidence review is finalized and both agents evaluate independently.</p>';
    } else {
      html += '<div class="ballot-grid">' + keys.map(function (side) {
        const b = st.ballots[side];
        const cls = side.toLowerCase();
        const voteCls = b.vote === "TIE" ? "warn" : (b.vote === "FOR" ? "for" : "against");
        let rows = "";
        CRITERIA.forEach(function (pair) {
          const f = (b.scores && b.scores.FOR && b.scores.FOR[pair[0]]) || 0;
          const a = (b.scores && b.scores.AGAINST && b.scores.AGAINST[pair[0]]) || 0;
          rows += "<tr><td>" + esc(pair[1]) + "</td><td>" + esc(f) + "</td><td>" + esc(a) + "</td></tr>";
        });
        const tf = b.scores && b.scores.FOR ? weighted(b.scores.FOR, w) : 0;
        const ta = b.scores && b.scores.AGAINST ? weighted(b.scores.AGAINST, w) : 0;
        rows += '<tr class="total"><td>Weighted (0–100)</td><td>' + fmt(tf) + "</td><td>" + fmt(ta) + "</td></tr>";
        return '<div class="ballot ' + cls + '"><div class="ballot-head"><h3>Ballot by ' + esc(side) + '</h3><span class="badge ' + voteCls + '">vote: ' + esc(b.vote) + "</span></div>" +
          '<table class="scores"><thead><tr><th>Criterion</th><th>FOR</th><th>AGAINST</th></tr></thead><tbody>' + rows + "</tbody></table>" +
          '<div class="label" style="font-size:0.7rem;text-transform:uppercase;letter-spacing:0.07em;color:var(--muted);font-weight:700">Rationale</div>' +
          '<p style="font-size:0.85rem;margin:0.15rem 0 0;white-space:pre-wrap">' + esc(b.rationale) + "</p></div>";
      }).join("") + "</div>";
    }
    if (st.verdict) {
      const v = st.verdict;
      const basisText = {
        unanimous_vote: "Both independent ballots voted for " + v.winner + ".",
        unanimous_tie: "Both independent ballots voted TIE.",
        average_scores_tiebreak: "The votes did not agree; the winner is the higher average weighted score (explicit tiebreak, not consensus).",
      }[v.basis] || v.basis;
      const winCls = v.winner === "FOR" ? "for" : (v.winner === "AGAINST" ? "against" : "warn");
      html += '<div class="verdict"><div class="badge-row"><span class="badge">preliminary verdict</span><span class="badge ' + winCls + '">winner: ' + esc(v.winner) + "</span></div>" +
        '<div class="winner">' + esc(v.winner === "TIE" ? "Tie" : v.winner + " prevails") + "</div>" +
        '<div class="basis">' + esc(basisText) + "</div>" +
        '<div class="verdict-grid">' +
          '<div class="stat"><div class="k">Vote status</div><div class="v">' + esc(v.vote_status) + "</div></div>" +
          '<div class="stat"><div class="k">Votes</div><div class="v">FOR ' + esc(v.votes.FOR || 0) + " · AGAINST " + esc(v.votes.AGAINST || 0) + " · TIE " + esc(v.votes.TIE || 0) + "</div></div>" +
          '<div class="stat"><div class="k">Average scores</div><div class="v">FOR ' + fmt(v.average_scores.FOR || 0) + " · AGAINST " + fmt(v.average_scores.AGAINST || 0) + "</div></div>" +
          '<div class="stat"><div class="k">Score leader</div><div class="v">' + esc(v.score_leader) + "</div></div>" +
          (v.dissent && v.dissent.length ? '<div class="stat"><div class="k">Dissent</div><div class="v">' + esc(v.dissent.join(", ")) + "</div></div>" : "") +
        "</div></div>";
    }
    html += "</section>";
    return html;
  }

  function renderRatification(cur) {
    const st = cur.state;
    const keys = SIDES.filter(function (sd) { return st.ratifications && st.ratifications[sd]; });
    let items = "";
    if (!keys.length) {
      items = '<p class="placeholder">No ratification responses yet. Both agents receive the preliminary verdict only after both ballots exist.</p>';
    } else {
      items = '<div class="ratify-list">' + keys.map(function (side) {
        const r = st.ratifications[side];
        const cls = side.toLowerCase();
        const decision = r.accept ? '<span class="badge ok">accepted</span>' : '<span class="badge bad">rejected</span>';
        return '<div class="ratify-item"><div class="badge-row"><span class="badge ' + cls + '">' + esc(side) + "</span>" + decision + "</div>" +
          (r.explanation ? '<div class="expl">' + esc(r.explanation) + "</div>" : "") + "</div>";
      }).join("") + "</div>";
    }
    let final = "";
    if (st.final_outcome) {
      const cls = { MUTUAL_AGREEMENT: "ok", TIE: "warn", ONE_SIDED_RATIFICATION: "warn", DISAGREEMENT: "bad", INCOMPLETE: "bad" }[st.final_outcome] || "warn";
      final = '<div class="final-outcome"><span class="outcome-label">Final outcome</span><span class="badge ' + cls + '">' + esc(st.final_outcome) + "</span></div>";
    }
    return '<section class="card"><div class="section-head"><h2>Ratification &amp; final outcome</h2><span class="sub">Consensus is never forced; disagreement is recorded</span></div>' + items + final + "</section>";
  }

  function submissionTemplate(cur, side) {
    const st = cur.state;
    const round = isRoundPhase(st.phase) ? roundOf(st.phase) : (st.current_round || 1);
    return JSON.stringify({
      protocol_version: "1.0",
      session_id: cur.config.session_id,
      round: round,
      side: side,
      argument: "",
      rebuttal: "",
      evidence: [],
      concessions: [],
      questions: [],
      uncertainties: [],
      request_end: false,
      improvements: [],
    }, null, 2);
  }

  function ballotTemplate(cur, side) {
    return JSON.stringify({
      protocol_version: "1.0",
      session_id: cur.config.session_id,
      evaluator: side,
      scores: {
        FOR: { evidence: 5, logic: 5, rebuttal: 5, intellectual_honesty: 5 },
        AGAINST: { evidence: 5, logic: 5, rebuttal: 5, intellectual_honesty: 5 },
      },
      vote: "TIE",
      rationale: "",
    }, null, 2);
  }

  function ratificationTemplate(cur, side) {
    return JSON.stringify({
      protocol_version: "1.0",
      session_id: cur.config.session_id,
      side: side,
      accept: true,
      explanation: "",
    }, null, 2);
  }

  function renderManualForm(cur) {
    const st = cur.state;
    let kind = null;
    let title = "";
    let hint = "";
    let side = "FOR";
    if (isRoundPhase(st.phase)) {
      kind = "submission";
      title = "Round submission";
      const tr = currentTranscript(st);
      const submitted = SIDES.filter(function (sd) { return tr && tr.submissions && tr.submissions[sd]; });
      hint = "Submit one side at a time (manual mode), or paste an agent's JSON output. A side's current-round submission stays hidden from the opponent until both exist." +
        (submitted.length ? " Already submitted this round: " + submitted.join(", ") + "." : "");
      side = submitted.indexOf("FOR") === -1 ? "FOR" : "AGAINST";
    } else if (st.phase === "BALLOT") {
      kind = "ballot";
      title = "Independent ballot";
      hint = "Score both positions from 0 to 10 on each criterion, vote FOR/AGAINST/TIE and give a rationale. Neither agent sees the other's ballot before both exist.";
      const done = SIDES.filter(function (sd) { return st.ballots && st.ballots[sd]; });
      side = done.indexOf("FOR") === -1 ? "FOR" : "AGAINST";
    } else if (st.phase === "RATIFICATION") {
      kind = "ratification";
      title = "Ratification response";
      hint = "Each agent explicitly accepts or rejects the preliminary verdict. Rejecting requires an explanation of the disagreement.";
      const done = SIDES.filter(function (sd) { return st.ratifications && st.ratifications[sd]; });
      side = done.indexOf("FOR") === -1 ? "FOR" : "AGAINST";
    }
    if (!kind) return "";
    const options = SIDES.map(function (sd) { return '<option value="' + sd + '"' + (sd === side ? " selected" : "") + ">" + sd + "</option>"; }).join("");
    return '<section class="card"><div class="section-head"><h2>' + esc(title) + ' <span class="sub">manual / JSON</span></h2></div>' +
      '<p class="control-note" style="margin-bottom:0.6rem">' + esc(hint) + "</p>" +
      '<div class="row-inline"><label style="max-width:180px">Side<select id="manual-side-' + kind + '">' + options + "</select></label>" +
      '<button type="button" class="btn" data-action="template" data-kind="' + kind + '">Load packet &amp; template</button></div>' +
      '<div class="packet-layout"><textarea id="manual-json-' + kind + '" class="code" spellcheck="false" aria-label="' + esc(title) + ' JSON"></textarea>' +
      '<div><button type="button" class="btn primary" data-action="submit-manual" data-kind="' + kind + '">Submit ' + esc(kind) + "</button></div>" +
      '<pre id="packet-view-' + kind + '" class="code" hidden></pre></div></section>';
  }

  function renderAudit(cur) {
    const audit = (cur.state.audit || []).slice().reverse();
    if (!audit.length) return "";
    return '<section class="card"><details><summary>Audit trail (' + audit.length + " events)</summary><ul class=\"audit-list\">" +
      audit.map(function (a) {
        return '<li><span class="at">' + esc(a.at) + '</span><span class="ev">' + esc(a.event) + "</span><span>" + esc(a.detail || "") + "</span></li>";
      }).join("") + "</ul></details></section>";
  }

  function renderMain() {
    const main = $("#main");
    if (!app.current) {
      main.innerHTML = '<div class="empty"><p>No debate selected.</p><p>Create a new debate from the sidebar to begin, or select an existing session to resume it.</p></div>';
      return;
    }
    const cur = app.current;
    main.innerHTML =
      renderHero(cur) +
      renderControls(cur) +
      renderRounds(cur) +
      renderEvidence(cur) +
      renderBallots(cur) +
      renderRatification(cur) +
      renderManualForm(cur) +
      renderAudit(cur);
  }

  async function runAction(btn, fn) {
    if (app.busy) return;
    app.busy = true;
    const prev = btn ? btn.textContent : "";
    if (btn) {
      btn.disabled = true;
      btn.textContent = "Working…";
    }
    try {
      await fn();
      await refreshAll(app.currentId);
    } catch (e) {
      if (e && e.name === "AbortError") {
        toast("Automated step paused before completion. The session kept its last committed state.");
      } else {
        toast(e.message, true);
      }
      try { await refreshAll(app.currentId); } catch (e2) { /* ignore */ }
    } finally {
      app.busy = false;
      if (btn && btn.isConnected) {
        btn.disabled = false;
        btn.textContent = prev;
      }
    }
  }

  async function onMainClick(ev) {
    const btn = ev.target.closest("[data-action]");
    if (!btn) return;
    const action = btn.dataset.action;
    const id = app.currentId;
    if (!id) return;
    const base = "/api/sessions/" + encodeURIComponent(id);

    if (action === "advance") {
      await runAction(btn, async function () {
        await api(base + "/advance", { method: "POST" });
        toast("Advanced to next phase.");
      });
      return;
    }
    if (action === "finalize") {
      await runAction(btn, async function () {
        await api(base + "/finalize-evidence", { method: "POST" });
        toast("Evidence ledger finalized. Ballots are now open.");
      });
      return;
    }
    if (action === "run") {
      const step = btn.dataset.step || "complete";
      const ctrl = new AbortController();
      app.autoAbort = ctrl;
      try {
        await runAction(btn, async function () {
          await api(base + "/run?step=" + encodeURIComponent(step), { method: "POST", signal: ctrl.signal });
          toast("Automated run finished.");
        });
      } finally {
        if (app.autoAbort === ctrl) app.autoAbort = null;
      }
      return;
    }
    if (action === "pause-auto") {
      app.autoPaused = true;
      saveAutoPaused();
      if (app.autoAbort) app.autoAbort.abort();
      renderMain();
      toast("Automation paused. Manual controls remain available.");
      return;
    }
    if (action === "resume-auto") {
      app.autoPaused = false;
      saveAutoPaused();
      renderMain();
      toast("Automation resumed.");
      return;
    }
    if (action === "template") {
      const kind = btn.dataset.kind;
      const sideEl = $("#manual-side-" + kind);
      const area = $("#manual-json-" + kind);
      const view = $("#packet-view-" + kind);
      const side = sideEl ? sideEl.value : "FOR";
      try {
        const packet = await api(base + "/packet?side=" + encodeURIComponent(side));
        if (view) {
          view.hidden = false;
          view.textContent = JSON.stringify(packet, null, 2);
        }
        if (area) {
          if (kind === "submission") area.value = submissionTemplate(app.current, side);
          else if (kind === "ballot") area.value = ballotTemplate(app.current, side);
          else area.value = ratificationTemplate(app.current, side);
        }
        toast("Packet and template loaded for " + side + ".");
      } catch (e) {
        toast(e.message, true);
      }
      return;
    }
    if (action === "submit-manual") {
      const kind = btn.dataset.kind;
      const area = $("#manual-json-" + kind);
      if (!area) return;
      const raw = area.value.trim();
      if (!raw) {
        toast("Nothing to submit — load a template or paste JSON first.", true);
        return;
      }
      try {
        JSON.parse(raw);
      } catch (e) {
        toast("Invalid JSON: " + e.message, true);
        return;
      }
      const path = kind === "submission" ? "/submit" : (kind === "ballot" ? "/ballot" : "/ratify");
      await runAction(btn, async function () {
        await api(base + path, { method: "POST", headers: { "Content-Type": "application/json" }, body: raw });
        toast(kind.charAt(0).toUpperCase() + kind.slice(1) + " accepted.");
      });
      return;
    }
  }

  async function onMainSubmit(ev) {
    const form = ev.target;
    if (!form.classList || !form.classList.contains("review-form")) return;
    ev.preventDefault();
    const id = app.currentId;
    if (!id) return;
    const fd = new FormData(form);
    const body = {
      claim_id: form.dataset.claim,
      outcome: fd.get("outcome"),
      source: fd.get("source"),
      note: fd.get("note"),
      reviewer: fd.get("reviewer"),
    };
    const btn = form.querySelector("button[type=submit]");
    await runAction(btn, async function () {
      await api("/api/sessions/" + encodeURIComponent(id) + "/review", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      toast("Review recorded for " + body.claim_id + ".");
    });
  }

  async function onCreate(ev) {
    ev.preventDefault();
    const form = ev.target;
    const errEl = $("#create-error");
    errEl.hidden = true;
    const fd = new FormData(form);
    const definitions = String(fd.get("definitions") || "").split(/\r?\n/).map(function (s) { return s.trim(); }).filter(Boolean);
    const payload = {
      motion: String(fd.get("motion") || "").trim(),
      scope: String(fd.get("scope") || "").trim(),
      definitions: definitions,
      for_position: String(fd.get("for_position") || "").trim(),
      against_position: String(fd.get("against_position") || "").trim(),
      max_rounds: Number(fd.get("max_rounds") || 10),
      rubric: String(fd.get("rubric") || "balanced"),
      special_instructions: String(fd.get("special_instructions") || "").trim(),
    };
    const sid = String(fd.get("session_id") || "").trim();
    if (sid) payload.session_id = sid;
    try {
      const created = await api("/api/sessions", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      form.reset();
      toast("Debate created: " + created.config.session_id);
      await refreshAll(created.config.session_id);
    } catch (e) {
      errEl.textContent = e.message;
      errEl.hidden = false;
    }
  }

  function setupAutoRefresh() {
    const box = $("#auto-refresh");
    box.addEventListener("change", function () {
      if (app.timer) {
        clearInterval(app.timer);
        app.timer = null;
      }
      if (box.checked) {
        app.timer = setInterval(function () {
          if (app.busy) return;
          const ae = document.activeElement;
          if (ae && /^(INPUT|TEXTAREA|SELECT)$/.test(ae.tagName)) return;
          refreshAll(app.currentId).catch(function () {});
        }, 5000);
      }
    });
  }

  async function init() {
    try {
      app.config = await api("/api/config");
    } catch (e) {
      app.config = { auto_run: false };
    }
    try {
      app.autoPaused = localStorage.getItem("forum.autoPaused") === "1";
    } catch (e) {
      app.autoPaused = false;
    }
    $("#refresh-btn").addEventListener("click", function () {
      refreshAll(app.currentId).catch(function (e) { toast(e.message, true); });
    });
    $("#create-form").addEventListener("submit", onCreate);
    $("#session-list").addEventListener("click", function (ev) {
      const btn = ev.target.closest("[data-session]");
      if (btn) openSession(btn.dataset.session);
    });
    $("#main").addEventListener("click", onMainClick);
    $("#main").addEventListener("submit", onMainSubmit);
    setupAutoRefresh();
    try {
      await refreshAll();
    } catch (e) {
      $("#main").innerHTML = '<div class="empty">Could not load sessions: ' + esc(e.message) + "</div>";
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
