"use strict";

const byID = (id) => document.getElementById(id);
const SVG = "http://www.w3.org/2000/svg";
const MAX_BYTES = 2 * 1024 * 1024;
const dash = "—";
let rawJSON = "";
let currentReport;
let currentFilename;
let request;
let selectedMark;

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function svg(tag, attrs) {
  const node = document.createElementNS(SVG, tag);
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
  return node;
}

function label(code) {
  return code.replaceAll("_", " ");
}

function setResult(id, text, tone) {
  const node = byID(id);
  node.textContent = text;
  node.dataset.tone = tone;
}

function fillList(id, pairs) {
  byID(id).replaceChildren(...pairs.map(([key, value]) => {
    const item = element("div");
    item.append(element("dt", key), element("dd", value));
    return item;
  }));
}

function rows(id, values, render) {
  const fragment = document.createDocumentFragment();
  for (const item of values) fragment.append(render(item));
  byID(id).replaceChildren(fragment);
}

function cell(text, heading = false) {
  const node = element(heading ? "th" : "td", text);
  if (heading) node.scope = "row";
  return node;
}

function statusText(code) {
  const node = element("span", label(code));
  node.dataset.tone = {matched: "good", mismatch: "bad", missing: "warn"}[code] || "neutral";
  return node;
}

// Preserve integers beyond JavaScript's safe number range before parsing the
// validator's canonical JSON. The first alternative consumes strings whole.
function parseReport(text) {
  return JSON.parse(text.replace(/("(?:[^"\\]|\\.)*")|(-?\d{16,})/g,
    (token, quoted) => quoted ? token : JSON.stringify(token)));
}

function timeScale(ns) {
  if (ns < 1000n) return [1n, " ns"];
  if (ns < 1000000n) return [1000n, " µs"];
  if (ns < 1000000000n) return [1000000n, " ms"];
  return [1000000000n, " s"];
}

function timeLabel(value, scale) {
  const ns = BigInt(value);
  const [divisor, unit] = scale || timeScale(ns);
  const rounded = (ns * 100n + divisor / 2n) / divisor;
  const decimal = String(rounded % 100n).padStart(2, "0").replace(/0+$/, "");
  return rounded / 100n + (decimal ? "." + decimal : "") + unit;
}

function timingCell(value) {
  const node = cell(timeLabel(value));
  node.title = value + " ns";
  return node;
}

function renderSummary(report) {
  const {execution_outcome: outcome, verification, counts, plan} = report;
  setResult("execution", outcome, {
    failed: "bad", incomplete: "warn", canceled: "warn",
  }[outcome] || "neutral");
  byID("execution-detail").textContent = label(report.execution_reason);
  setResult("verdict", verification.verdict, {
    PASS: "good", FAIL: "bad", INCONCLUSIVE: "warn", NOT_EVALUATED: "neutral",
  }[verification.verdict]);
  byID("verdict-detail").textContent = label(verification.reason);
  fillList("run-meta", [
    ["Attempted / planned", counts.attempted + " / " + counts.planned],
    ["Headers", counts.headers_received],
    ["Reads complete", counts.reads_completed],
    ["Status mismatches", counts.status_mismatches],
    ["Concurrency", plan.concurrency],
    ["Seed", plan.seed ?? dash],
    ["Peak client in-flight", counts.attempted ? report.peak_client_in_flight : dash],
    ["Max batch dispatch spread", counts.attempted ? timeLabel(report.max_batch_dispatch_spread_ns) : dash],
    ["Exit code", report.exit_code],
  ]);
}

function intervalDetails(d) {
  return "#" + d.sequence + " · dispatch " + d.dispatch_offset_ns +
    " ns · completion " + d.completion_offset_ns + " ns · duration " + d.duration_ns + " ns";
}

function selectInterval(mark) {
  if (selectedMark) {
    selectedMark.tabIndex = -1;
    selectedMark.setAttribute("aria-pressed", "false");
    selectedMark.closest("tr").classList.remove("selected");
  }
  selectedMark = mark;
  mark.tabIndex = 0;
  mark.setAttribute("aria-pressed", "true");
  mark.closest("tr").classList.add("selected");
  byID("interval").textContent = mark.title;
}

function traceMark(d, end) {
  const mark = element("button", undefined, "trace-mark");
  mark.type = "button";
  mark.title = intervalDetails(d);
  mark.setAttribute("aria-label", mark.title);
  mark.setAttribute("aria-pressed", "false");
  mark.tabIndex = -1;
  if (d.error_code) mark.dataset.tone = "bad";

  const plot = svg("svg", {viewBox: "0 0 1000 16", preserveAspectRatio: "none", "aria-hidden": "true"});
  const line = (attrs) => svg("line", {...attrs, "vector-effect": "non-scaling-stroke"});
  plot.append(line({x1: 4, x2: 996, y1: 8, y2: 8, class: "grid"}));
  const x = (ns) => end === 0n ? 4 : 4 + Number(BigInt(ns) * 992000n / end) / 1000;
  const start = x(d.dispatch_offset_ns);
  const finish = x(d.completion_offset_ns);
  const midpoint = (start + finish) / 2;
  mark.dataset.span = end === 0n ? 0 : Number(d.duration_ns) / Number(end) * .992;
  plot.append(
    line({x1: start, x2: finish, y1: 8, y2: 8, class: "interval"}),
    line({x1: midpoint, x2: midpoint, y1: 4, y2: 12, class: "interval point"}),
  );
  mark.append(plot);
  return mark;
}

function renderDeliveries(report) {
  byID("delivery-count").textContent = report.counts.planned;
  let end = 0n;
  for (const d of report.deliveries) {
    if (d.attempted && BigInt(d.completion_offset_ns) > end) end = BigInt(d.completion_offset_ns);
  }
  byID("axis-start").textContent = report.counts.attempted ? "0 ns" : "";
  byID("axis-end").textContent = end > 0n ? timeLabel(end) : "";
  selectedMark = null;
  const marks = [];
  rows("delivery-rows", report.deliveries, (d) => {
    const row = element("tr", undefined, d.attempted ? "" : "unattempted");
    const trace = cell(d.attempted ? undefined : "Unattempted");
    trace.className = "trace-cell";
    if (d.attempted) {
      const mark = traceMark(d, end);
      const index = marks.push(mark) - 1;
      mark.addEventListener("click", () => selectInterval(mark));
      mark.addEventListener("keydown", (event) => {
        const next = {
          ArrowUp: Math.max(0, index - 1),
          ArrowDown: Math.min(marks.length - 1, index + 1),
          Home: 0, End: marks.length - 1,
        }[event.key];
        if (next === undefined) return;
        event.preventDefault();
        selectInterval(marks[next]);
        marks[next].focus();
      });
      trace.append(mark);
    }

    const check = cell();
    check.append(statusText(d.status_check));
    row.append(
      cell("#" + d.sequence, true),
      trace,
      d.attempted ? timingCell(d.duration_ns) : cell(dash),
      cell(d.attempted ? d.dispatch_order : dash),
      cell(d.attempted ? d.completion_order : dash),
      cell(d.http_status || (d.attempted ? "Unconfirmed" : dash)),
      cell(d.attempted ? (d.read_complete ? "Complete" : "Incomplete") : dash),
      check,
      cell(d.error_code || dash),
    );
    return row;
  });
  if (marks.length) selectInterval(marks[0]);
  else byID("interval").textContent = "No observed client timing.";
}

const traceScroll = document.querySelector(".trace-scroll");
const traceHint = byID("trace-scroll-hint");
function updateTrace() {
  if (!traceScroll.clientWidth) return;
  const overflow = traceScroll.scrollWidth > traceScroll.clientWidth;
  traceHint.hidden = !overflow;
  if (overflow) traceScroll.setAttribute("aria-describedby", traceHint.id);
  else traceScroll.removeAttribute("aria-describedby");

  const width = traceScroll.querySelector(".trace-mark svg")?.getBoundingClientRect().width;
  if (!width) return;
  for (const mark of traceScroll.querySelectorAll(".trace-mark")) {
    mark.classList.toggle("subpixel", Number(mark.dataset.span) * width < 1);
  }
}

const traceResize = new ResizeObserver(updateTrace);
traceResize.observe(traceScroll);
traceResize.observe(traceScroll.querySelector("table"));

const ASSERTION_PAGE_SIZE = 100;
let assertionPage = 0;

function renderAssertions(verification, counts) {
  const assertions = verification.assertions;
  byID("assertion-count").textContent = assertions.length;
  byID("assertions-empty").hidden = assertions.length !== 0;
  byID("assertion-table").hidden = assertions.length === 0;
  byID("assertion-summary").hidden = !assertions.length && !verification.http_status;
  const http = verification.http_status ?
    "Verification HTTP " + verification.http_status + " · Read " + (verification.read_complete ? "complete" : "incomplete") + " · " : "";
  byID("assertion-summary").textContent = http +
    counts.matched + " matched · " + counts.mismatch + " mismatch · " + counts.missing +
    " missing · " + counts.not_evaluated + " not evaluated";
  renderAssertionPage(assertions, 0);
}

function renderAssertionPage(assertions, page) {
  const last = Math.max(0, Math.ceil(assertions.length / ASSERTION_PAGE_SIZE) - 1);
  assertionPage = Math.max(0, Math.min(page, last));
  const start = assertionPage * ASSERTION_PAGE_SIZE;
  const end = Math.min(assertions.length, start + ASSERTION_PAGE_SIZE);
  const table = byID("assertion-table");
  table.scrollTop = 0;
  byID("assertion-pages").hidden = last === 0;
  byID("assertion-range").textContent = end ? (start + 1) + "–" + end + " of " + assertions.length : "";
  byID("assertion-first").disabled = byID("assertion-prev").disabled = assertionPage === 0;
  byID("assertion-last").disabled = byID("assertion-next").disabled = assertionPage === last;
  rows("assertion-rows", assertions.slice(start, end), (assertion) => {
    const row = element("tr");
    const outcome = cell();
    outcome.append(statusText(assertion.outcome));
    row.append(cell("#" + assertion.id, true), outcome);
    return row;
  });
}

for (const [id, getPage] of Object.entries({
  first: () => 0, prev: () => assertionPage - 1, next: () => assertionPage + 1,
  last: (count) => Math.ceil(count / ASSERTION_PAGE_SIZE) - 1,
})) {
  const button = byID("assertion-" + id);
  button.addEventListener("click", () => {
    const items = currentReport.verification.assertions;
    renderAssertionPage(items, getPage(items.length));
    if (button.disabled) byID("assertion-" + (assertionPage === 0 ? "next" : "prev")).focus();
  });
}

function renderPlan(report) {
  const {plan} = report;
  const metadata = [
    ["Schema", report.schema_version], ["Planner", report.planner_version], ["Report version", report.faultline_version],
    ["Order", plan.order], ["Delay mode", plan.delay_mode], ["Initial delay", timeLabel(plan.initial_delay_ns)],
    ["Between batches", timeLabel(plan.between_batches_ns)],
  ];
  if (plan.delay_mode === "jitter") metadata.push(["Max jitter", timeLabel(plan.max_jitter_ns)]);
  fillList("plan-meta", metadata);
  rows("plan-rows", plan.entries, (entry) => {
    const row = element("tr");
    row.append(cell("#" + entry.sequence, true), cell(entry.id), cell(entry.batch), timingCell(entry.delay_ns));
    return row;
  });
}

function showReport(text, filename) {
  const report = parseReport(text);
  currentReport = report;
  currentFilename = filename || "Startup report";
  rawJSON = text;
  byID("raw-source").textContent = rawJSON;
  byID("copy").hidden = false;
  const source = byID("source");
  source.textContent = currentFilename;
  source.title = currentFilename;
  source.tabIndex = 0;
  renderSummary(report);
  renderDeliveries(report);
  renderAssertions(report.verification, report.counts.assertions);
  renderPlan(report);
  byID("report").hidden = false;
  byID("empty").hidden = true;
  updateTrace();
}

function notice(message, kind = "error") {
  const banner = byID("status");
  banner.textContent = kind === "error" && currentReport ?
    message + " Still showing " + currentFilename + "." : message;
  banner.dataset.kind = kind;
  banner.hidden = !message;
}

async function loadReport(file) {
  if (request) request.abort();
  const pending = new AbortController();
  request = pending;
  if (file && file.size > MAX_BYTES) {
    notice("Report exceeds 2 MiB.");
    return;
  }
  if (file) notice("Validating report…", "progress");
  try {
    const response = await fetch(file ? "/api/validate" : "/api/report", file ? {
      method: "POST", headers: {"Content-Type": "application/json"}, body: file, signal: pending.signal,
    } : {signal: pending.signal});
    if (pending.signal.aborted) return;
    if (response.status === 204) return;
    if (!response.ok) {
      notice({
        400: "Invalid report.",
        413: "Report exceeds 2 MiB.",
        422: "Unsupported report version.",
        503: "Inspector busy. Try again.",
      }[response.status] || "Could not load the report.");
      return;
    }
    const text = await response.text();
    if (!pending.signal.aborted) {
      showReport(text, file ? file.name : byID("source").dataset.startupName);
      notice("");
    }
  } catch (error) {
    if (!pending.signal.aborted && error.name !== "AbortError") notice("Could not load report.");
  }
}

byID("choose").addEventListener("click", () => byID("file").click());
byID("file").addEventListener("change", (event) => {
  const [file] = event.target.files;
  if (file) loadReport(file);
  event.target.value = "";
});

const dropTarget = byID("drop-target");
let dragDepth = 0;
function draggingFiles(event) {
  return event.dataTransfer && event.dataTransfer.types.includes("Files");
}
document.addEventListener("dragenter", (event) => {
  if (!draggingFiles(event)) return;
  event.preventDefault();
  dragDepth++;
  dropTarget.hidden = false;
});
document.addEventListener("dragover", (event) => {
  if (!draggingFiles(event)) return;
  event.preventDefault();
  event.dataTransfer.dropEffect = "copy";
});
document.addEventListener("dragleave", () => {
  if (dragDepth > 0 && --dragDepth === 0) dropTarget.hidden = true;
});
document.addEventListener("drop", (event) => {
  if (!draggingFiles(event)) return;
  event.preventDefault();
  dragDepth = 0;
  dropTarget.hidden = true;
  const files = event.dataTransfer.files;
  if (files.length === 1) loadReport(files[0]);
  else if (files.length > 1) notice("Drop one report at a time.");
});

const tabs = Array.from(document.querySelectorAll('[role="tab"]'));
function showTab(tab) {
  for (const item of tabs) {
    const selected = item === tab;
    item.setAttribute("aria-selected", String(selected));
    item.tabIndex = selected ? 0 : -1;
    byID(item.getAttribute("aria-controls")).hidden = !selected;
  }
}
for (const [index, tab] of tabs.entries()) {
  tab.addEventListener("click", () => showTab(tab));
  tab.addEventListener("keydown", (event) => {
    const next = {
      ArrowLeft: (index + tabs.length - 1) % tabs.length,
      ArrowRight: (index + 1) % tabs.length,
      Home: 0, End: tabs.length - 1,
    }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    showTab(tabs[next]);
    tabs[next].focus();
  });
}

byID("copy").addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText(rawJSON);
    notice("JSON copied.", "success");
  } catch {
    showTab(byID("tab-raw"));
    const source = byID("raw-source");
    source.focus();
    const range = document.createRange();
    range.selectNodeContents(source);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
    notice("JSON selected. Use your browser’s copy shortcut.", "progress");
  }
});

loadReport();
