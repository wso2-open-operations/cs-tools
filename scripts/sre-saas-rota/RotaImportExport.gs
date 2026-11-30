/**
 * ============================================================================
 *  ABT ON-CALL ROTATION GENERATOR  (Google Apps Script) — dual team
 * ============================================================================
 *  • Separate DAY rotations for ARTEMIS and APOLLO (TZ1 + TZ2).
 *  • One shared NIGHT rotation (TZ3 / NLK) drawn from both teams.
 *  • Weekends are two shifts, as on the CSM portal's SaaS rota:
 *      Day   06:00 - 18:00 IST  per team    (portal code SRE_WE_DAY)
 *      Night 18:00 - 06:00 IST  shared TZ3  (portal code SRE_WE_NIGHT)
 *    They replaced the weekend TZ1+2 (06:00 - 21:00) / TZ3 (21:00 - 06:00).
 *  • One shared LEAVES tracker (current month → 31 Dec of this year).
 *
 *  GENERATION IS ONE MONTH AT A TIME AND NEVER OVERWRITES.
 *  Each click generates the next month that has NO tab yet (starting at the
 *  current month); existing months are left untouched so manual edits survive.
 *
 *  All sheets are written with bulk array writes (fast, avoids the
 *  "Service Spreadsheets failed" overload error on wide sheets).
 *
 *  INSTALL: Extensions ▸ Apps Script ▸ paste ▸ Save ▸ reload ▸ "ABT Rotation" menu.
 * ============================================================================
 */

const RUN = { crWeekdaysOnly: true };

const TAB = {
  details: 'Engineer Details',
  leaves:  'Leaves',
  artemis: 'Artemis Rotation - ',
  apollo:  'Apollo Rotation - ',
  tz3:     'Shared TZ3 - ',
};

// Suffix of a tab still being written; it takes its real name only when complete.
const STAGING = ' (generating)';

const ELIG_ROT = 'Rotation-eligible';
const ELIG_CE  = 'Customer-Engagement-only';
const LEAVE_TYPES = ['Annual', 'Lieu Leave', 'Leave'];

const TZLAB = {
  TZ1: 'TZ1\n06:00 - 15:00 IST',
  TZ2: 'TZ2\n12:00 - 21:00 IST',
  TZ3: 'TZ3 (NLK)\n21:00 - 06:00 (+1) IST',
};

// Weekend shifts (Sat + Sun). Weekdays keep TZ1, TZ2 and TZ3 above.
const WEEKEND = {
  day:   { row: 'Day On-Call (Sat+Sun)',   block: 'Weekend Day\n06:00 - 18:00 IST' },
  night: { row: 'Night On-Call (Sat+Sun)', block: 'Weekend Night\n18:00 - 06:00 (+1) IST' },
};

const UI = { header:'#1f3864', headerTxt:'#ffffff', band:'#d9e1f2', bandAlt:'#e2d4f0',
             warn:'#ffc7ce', sep:'#6a1b9a', border:'#9aa0a6', teamHdr:'#e8702a' };
const WK = { satHdr:'#ffd966', sunHdr:'#ea9999', satBody:'#fff7d6', sunBody:'#fce4e4' };
const LEAVE_COLOURS = { 'Annual':'#9fc5e8', 'Lieu Leave':'#b6d7a8', 'Leave':'#ea9999' };
const SIZE = { rotDay:108, rotName:165, rotRole:130, rotRow:27, lvDay:54, lvName:180, lvRow:24 };

// =====================  ROSTER  ============================================
// The roster lives ENTIRELY on the "Engineer Details" tab — no engineer names,
// colours, eligibility or NLK flags are stored in this code. Each engineer's
// colour is read from the background of their Name cell on that tab.
//   Apollo  table: cols A(Name) B(Eligibility) C(NLK), data from row 3
//   Artemis table: cols E(Name) F(Eligibility) G(NLK), data from row 3
// See rosterFromSheet_() below.

// ---------------------------------------------------------------------------
//  MENU
// ---------------------------------------------------------------------------
function onOpen() {
  // Setup / rebuild entries removed from the menu — the data tabs are already
  // populated. setupDataTabs() / buildLeavesTab() remain in this file and can
  // still be run manually from the Apps Script editor if ever needed.
  SpreadsheetApp.getUi().createMenu('ABT Rotation')
    .addItem('Generate next Artemis month', 'generateArtemis')
    .addItem('Generate next Apollo month', 'generateApollo')
    .addItem('Generate next Shared TZ3 month', 'generateSharedTZ3')
    .addSeparator()
    .addItem('Generate next month for ALL', 'generateAll')
    .addSeparator()
    .addItem('Extend Leaves tab (keeps every mark)', 'buildLeavesTab')
    .addToUi();
}

// ===========================================================================
//  BULK RENDERER  (collect cells/merges, then write in a few array calls)
// ===========================================================================
function Renderer() { this.ops = []; this.merges = []; this.maxR = 1; this.maxC = 1; }
Renderer.prototype.cell = function (r, c, v, o) {
  o = o || {};
  this.ops.push({ r:r, c:c, v:v, bg:o.bg, fc:o.fc, bold:o.bold });
  if (r > this.maxR) this.maxR = r;
  if (c > this.maxC) this.maxC = c;
};
Renderer.prototype.block = function (r, c, nr, nc, v, o) {            // merged label
  o = o || {};
  this.merges.push({ r:r, c:c, nr:nr, nc:nc, wrap: o.wrap !== false });
  this.cell(r, c, v, o);
  if (r + nr - 1 > this.maxR) this.maxR = r + nr - 1;
  if (c + nc - 1 > this.maxC) this.maxC = c + nc - 1;
};
Renderer.prototype.flush = function (sh, dayCol0, nd) {
  ensureSize_(sh, this.maxR, this.maxC);
  const R = this.maxR, C = this.maxC;
  const V = mat_(R, C, ''), BG = mat_(R, C, null), FC = mat_(R, C, null), FW = mat_(R, C, null);
  this.ops.forEach(o => {
    const i = o.r - 1, j = o.c - 1;
    V[i][j] = (o.v == null ? '' : o.v);
    if (o.bg) BG[i][j] = o.bg;
    if (o.fc) FC[i][j] = o.fc;
    if (o.bold) FW[i][j] = 'bold';
  });
  const rng = sh.getRange(1, 1, R, C);
  rng.setValues(V).setBackgrounds(BG).setFontColors(FC).setFontWeights(FW)
     .setFontFamily('Arial').setVerticalAlignment('middle');
  this.merges.forEach(m => {
    const mr = sh.getRange(m.r, m.c, m.nr, m.nc).merge().setVerticalAlignment('middle');
    if (m.wrap) mr.setWrap(true);
  });
  if (dayCol0 && nd) sh.getRange(1, dayCol0, R, nd).setHorizontalAlignment('center');
  rng.setBorder(true, true, true, true, true, true, UI.border, null);
};

function mat_(r, c, fill) { const a = new Array(r); for (let i = 0; i < r; i++) { a[i] = new Array(c); for (let j = 0; j < c; j++) a[i][j] = fill; } return a; }
function ensureSize_(sh, rows, cols) {
  const mc = sh.getMaxColumns(), mr = sh.getMaxRows();
  if (mc < cols) sh.insertColumnsAfter(mc, cols - mc);
  if (mr < rows) sh.insertRowsAfter(mr, rows - mr);
}

// ===========================================================================
//  SETUP
// ===========================================================================
function setupDataTabs() {
  const ss = SpreadsheetApp.getActiveSpreadsheet();
  setupCore_(ss);
  SpreadsheetApp.getUi().alert(
    'Data tabs ready.\n\n• "Engineer Details" – both teams (Eligibility / NLK).\n' +
    '• "Leaves" – shared, runs to 31 Dec ' + (new Date()).getFullYear() + '.\n\n' +
    'Generate rotations from the "ABT Rotation" menu (one month per click).');
}

function setupCore_(ss) {
  ['Artemis Engineer Details', 'Artemis Leaves [Months Horizontal]',
   'Artemis Leaves (Months Horizontal)', 'Control'].forEach(n => { const s = ss.getSheetByName(n); if (s) { try { ss.deleteSheet(s); } catch (e) {} } });
  buildDetailsTab_(ss);
  buildLeavesTab();
}

function buildDetailsTab_(ss) {
  // The Engineer Details tab is user-owned (the roster source). Never overwrite
  // it. Only create an EMPTY template (headers + dropdowns, no engineer rows)
  // when it does not exist yet, so a fresh sheet has something to fill in.
  if (ss.getSheetByName(TAB.details)) return;
  const sh = ss.insertSheet(TAB.details, 0);
  const R = new Renderer();
  rosterTable_(R, 'Apollo', 1);
  rosterTable_(R, 'Artemis', 5);
  R.flush(sh);

  const eligRule = SpreadsheetApp.newDataValidation().requireValueInList([ELIG_ROT, ELIG_CE], true).build();
  const nlkRule  = SpreadsheetApp.newDataValidation().requireValueInList(['Yes', 'No'], true).build();
  [1, 5].forEach(c => {
    sh.getRange(3, c + 1, 80).setDataValidation(eligRule);
    sh.getRange(3, c + 2, 80).setDataValidation(nlkRule);
  });
  [1, 5].forEach(c => sh.setColumnWidth(c, 130));
  [2, 6].forEach(c => sh.setColumnWidth(c, 200));
  [3, 7].forEach(c => sh.setColumnWidth(c, 60));
  sh.setColumnWidth(4, 26);
  sh.setRowHeights(1, 2, 24);
  sh.setFrozenRows(2);
}

function rosterTable_(R, team, c0) {
  R.block(1, c0, 1, 3, team + ' Team', { bg: UI.teamHdr, fc: '#ffffff', bold: true });
  ['Name','Eligibility','NLK'].forEach((h, j) => R.cell(2, c0 + j, h, { bg: UI.header, fc: UI.headerTxt, bold: true }));
  // no engineer rows are written from code — fill them in on the sheet
}

// ===========================================================================
//  LEAVES (current month → 31 Dec this year, coloured dropdown, bulk write)
// ===========================================================================
function buildLeavesTab() {
  const ss = SpreadsheetApp.getActiveSpreadsheet();
  const old = ss.getSheetByName(TAB.leaves);
  // A snapshot that fails throws, so the old tab and its marks are never lost.
  const existing = old ? snapshotLeaves_(old) : {};
  // Build the new tab under a staging name; the old one is replaced only once
  // every write has succeeded. A staging tab left by a failed run is discarded.
  const stagingName = TAB.leaves + STAGING;
  const stale = ss.getSheetByName(stagingName);
  if (stale) ss.deleteSheet(stale);
  const sh = ss.insertSheet(stagingName);

  const months = leavesRange_(ss);
  const cols = daysOf_(months);
  const R = new Renderer();

  R.cell(1, 1, 'Engineer', { bg: UI.header, fc: UI.headerTxt, bold: true });
  R.cell(3, 1, 'Name / Date →', { bg: UI.header, fc: UI.headerTxt, bold: true });

  let c = 2, mi = 0;
  months.forEach(m => {
    const nd = daysInMonth_(m.year, m.month);
    R.block(1, c, 1, nd, monthName_(m.month) + ' ' + m.year, { bg: mi % 2 ? UI.bandAlt : UI.band, bold: true, wrap: false });
    c += nd; mi++;
  });
  cols.forEach((col, i) => {
    const cc = i + 2, wkBg = col.dow === 'Sat' ? WK.satHdr : (col.dow === 'Sun' ? WK.sunHdr : null);
    R.cell(2, cc, col.dow, { bg: wkBg });
    R.cell(3, cc, col.day, { bg: wkBg || UI.header, fc: wkBg ? '#000000' : UI.headerTxt, bold: true });
  });

  // Apollo block, black separator strip, Artemis block — from the Engineer Details tab
  const sheetRoster = rosterFromSheet_(ss);
  const groups = [['Apollo', sheetRoster.Apollo], ['Artemis', sheetRoster.Artemis]];
  const blocks = []; let sepRow = null; let row = 4;
  groups.forEach((g, gi) => {
    const start = row;
    g[1].forEach(e => {
      const hex = norm_(e.colour);
      R.cell(row, 1, e.name, { bg: hex, fc: fontFor_(hex), bold: true });
      cols.forEach((col, i) => {
        const mark = existing[e.name] && existing[e.name][col.iso];
        const wkBg = col.dow === 'Sat' ? WK.satBody : (col.dow === 'Sun' ? WK.sunBody : null);
        R.cell(row, i + 2, mark || '', { bg: mark ? LEAVE_COLOURS[mark] : wkBg });
      });
      row++;
    });
    blocks.push({ start: start, count: g[1].length });
    if (gi < groups.length - 1 && g[1].length) {        // black strip between teams
      for (let cc = 1; cc <= cols.length + 1; cc++) R.cell(row, cc, '', { bg: '#000000' });
      sepRow = row; row++;
    }
  });
  const lastRow = row - 1;

  R.flush(sh, 2, cols.length);

  // keep the month-band row as TEXT (otherwise Sheets coerces "June 2026" into a
  // date, which previously broke leave-column mapping)
  let totalDayCols = 0; months.forEach(m => totalDayCols += daysInMonth_(m.year, m.month));
  if (totalDayCols > 0) {
    sh.getRange(1, 2, 1, totalDayCols).setNumberFormat('@');
    let bc = 2; months.forEach(m => { sh.getRange(1, bc).setValue(monthName_(m.month) + ' ' + m.year); bc += daysInMonth_(m.year, m.month); });
  }

  // dropdown + coloured conditional formatting on each engineer block (skips the strip)
  const dv = SpreadsheetApp.newDataValidation().requireValueInList(LEAVE_TYPES, true).build();
  const ranges = blocks.filter(b => b.count > 0).map(b => sh.getRange(b.start, 2, b.count, cols.length));
  if (ranges.length) {
    ranges.forEach(rg => rg.setDataValidation(dv));
    const rules = LEAVE_TYPES.map(t => SpreadsheetApp.newConditionalFormatRule()
      .whenTextEqualTo(t).setBackground(LEAVE_COLOURS[t]).setBold(true).setRanges(ranges).build());
    sh.setConditionalFormatRules(rules);
  }

  sh.setColumnWidth(1, SIZE.lvName);
  sh.setColumnWidths(2, cols.length, SIZE.lvDay);
  sh.setRowHeights(1, lastRow, SIZE.lvRow);
  if (sepRow) sh.setRowHeight(sepRow, 10);              // thin strip
  sh.setFrozenRows(3); sh.setFrozenColumns(1);

  SpreadsheetApp.flush();
  if (old) ss.deleteSheet(old);
  sh.setName(TAB.leaves);
  ss.setActiveSheet(sh);
  ss.moveActiveSheet(2);
}

// ===========================================================================
//  GENERATION — one month at a time, never overwrites
// ===========================================================================
function generateArtemis()  { genTeam_('Artemis', TAB.artemis); }
function generateApollo()   { genTeam_('Apollo',  TAB.apollo);  }
function generateSharedTZ3(){ genNight_(); }
function generateAll() {
  const a = genTeam_('Artemis', TAB.artemis, true);
  const p = genTeam_('Apollo',  TAB.apollo,  true);
  const n = genNight_(true);
  SpreadsheetApp.getUi().alert('Generated next available month:\n• Artemis – ' + a +
    '\n• Apollo – ' + p + '\n• Shared TZ3 – ' + n);
}

function genTeam_(team, prefix, silent) {
  const ss = SpreadsheetApp.getActiveSpreadsheet();
  const roster = readRoster_(ss, team), leaves = readLeaves_(ss);
  if (!roster.length) {
    if (!silent) SpreadsheetApp.getUi().alert('No ' + team + ' engineers found on the "' + TAB.details + '" tab. Add them there first.');
    return '(no ' + team + ' engineers)';
  }
  if (!roster.some(e => e.elig === ELIG_ROT && e.nlk === 'No')) {
    if (!silent) SpreadsheetApp.getUi().alert('No rotation-eligible day engineers (NLK = No) for ' + team + ' on the "' + TAB.details + '" tab.');
    return '(no eligible ' + team + ' day pool)';
  }
  const t = nextMonthFor_(ss, prefix);
  const gap = leavesGap_(ss, t.year, t.month);
  if (gap) { if (!silent) SpreadsheetApp.getUi().alert(gap); return '(not generated: ' + gap + ')'; }
  writeTeamMonth_(ss, team, prefix, t.year, t.month, roster, leaves);
  const label = monthName_(t.month) + ' ' + t.year;
  if (!silent) SpreadsheetApp.getUi().alert('Generated ' + team + ' rotation for ' + label + '.');
  return label;
}
function genNight_(silent) {
  const ss = SpreadsheetApp.getActiveSpreadsheet();
  const a = readRoster_(ss, 'Artemis'), p = readRoster_(ss, 'Apollo');
  const night = a.concat(p).filter(e => e.nlk === 'Yes'), leaves = readLeaves_(ss);
  if (!night.length) {
    if (!silent) SpreadsheetApp.getUi().alert('No NLK engineers (NLK = Yes) on the "' + TAB.details + '" tab — nothing to schedule for Shared TZ3.');
    return '(no NLK engineers)';
  }
  const t = nextMonthFor_(ss, TAB.tz3);
  const gap = leavesGap_(ss, t.year, t.month);
  if (gap) { if (!silent) SpreadsheetApp.getUi().alert(gap); return '(not generated: ' + gap + ')'; }
  writeNightMonth_(ss, t.year, t.month, night, leaves);
  const label = monthName_(t.month) + ' ' + t.year;
  if (!silent) SpreadsheetApp.getUi().alert('Generated Shared TZ3 rotation for ' + label + '.');
  return label;
}
// A month is generated only once the Leaves tab has every one of its days and
// the first three of the next (the Mon+Tue lieu leave a month-end weekend earns
// can fall there), so leave for it can be marked first and earned leave always
// has a cell. Returns why not, or '' when it is covered.
function leavesGap_(ss, year, month) {
  const sh = ss.getSheetByName(TAB.leaves);
  const label = monthName_(month) + ' ' + year;
  if (!sh) return 'There is no "' + TAB.leaves + '" tab, so leave for ' + label + ' cannot be checked.';
  const cols = leaveColumns_(sh.getDataRange().getValues());
  const nd = daysInMonth_(year, month);
  for (let d = 1; d <= nd + 3; d++) {
    if (!cols[isoStr_(new Date(year, month - 1, d))]) {
      return 'The "' + TAB.leaves + '" tab does not cover ' + label + ' yet. Run "ABT Rotation > Extend Leaves tab", ' +
             'mark the leave for ' + label + ', then generate again.';
    }
  }
  return '';
}

function nextMonthFor_(ss, prefix) {
  const now = new Date(); let y = now.getFullYear(), m = now.getMonth() + 1;
  for (let i = 0; i < 120; i++) {
    if (!ss.getSheetByName(prefix + monthName_(m) + ' ' + y)) return { year:y, month:m };
    m++; if (m > 12) { m = 1; y++; }
  }
  return { year:y, month:m };
}

// ===========================================================================
//  ENGINE
// ===========================================================================
function buildTeamSchedule_(year, month, roster, leaves) {
  const nd = daysInMonth_(year, month);
  const dayPool = roster.filter(e => e.elig === ELIG_ROT && e.nlk === 'No').map(e => e.name);
  const onLeave = (n, iso) => leaves.has(n + '|' + iso);
  const s = { TZ1:{L1:{},L2:{},CR1:{},CR2:{}}, TZ2:{L1:{},L2:{},CR1:{},CR2:{}}, RnD:{}, WK:{oncall:{},esc:{}}, lieu: [] };

  // Per calendar week (GLOBAL week serial — does NOT reset each month, so the
  // rotation keeps advancing across month boundaries and stays fair long-term):
  // split the day pool into TZ1/TZ2 and fix a CR pair per TZ for the WHOLE week.
  // The pair is chosen from engineers NOT on leave that week (Mon–Fri of the real
  // calendar week, even if it spans two months), so people on leave are never
  // pinned as CR — and both month tabs of a split week agree on the same pair.
  const plan = {};

  // CR plan for one week, given the previous week's plan. Rule: a CR serves at
  // most ONE week (Mon-Fri) and then rotates back into the L1 / RnD pool, so —
  // as far as the leave situation allows — nobody is CR two consecutive weeks.
  function computeWeek_(wi) {
    // Rotate TWO positions per week so this week's nominal CR pair never
    // overlaps last week's.
    const rotated = rotate_(dayPool, dayPool.length ? (wi * 2) % dayPool.length : 0);
    const half = Math.ceil(rotated.length / 2);
    const pools = { TZ1: rotated.slice(0, half), TZ2: rotated.slice(half) };
    const wd = weekdaysOfGWeek_(wi);
    const prevCR = {};
    if (plan[wi - 1]) ['TZ1','TZ2'].forEach(tz => plan[wi - 1][tz].cr.forEach(n => { if (n) prevCR[n] = true; }));
    const isAvail = n => wd.every(iso => !onLeave(n, iso));

    // Best-effort balancing: if one TZ half cannot field two fresh CRs (available
    // and not CR last week) while the other half has spares, swap one member
    // across the halves so both TZs can avoid a consecutive-week CR. The swap is
    // deterministic, so every month generation reconstructs the same chain.
    for (let pass = 0; pass < 2; pass++) {
      const fresh = {
        TZ1: pools.TZ1.filter(n => isAvail(n) && !prevCR[n]),
        TZ2: pools.TZ2.filter(n => isAvail(n) && !prevCR[n])
      };
      let poor = null, rich = null;
      if (fresh.TZ1.length < 2 && fresh.TZ2.length > 2) { poor = 'TZ1'; rich = 'TZ2'; }
      else if (fresh.TZ2.length < 2 && fresh.TZ1.length > 2) { poor = 'TZ2'; rich = 'TZ1'; }
      else break;
      const give = fresh[rich][fresh[rich].length - 1];                       // rich half's spare fresh person
      const take = pools[poor].find(n => !isAvail(n)) ||                      // prefer trading away someone on leave
                   pools[poor].find(n => prevCR[n]) ||                        // else last week's CR
                   pools[poor][pools[poor].length - 1];
      if (!give || !take || give === take) break;
      pools[rich][pools[rich].indexOf(give)] = take;
      pools[poor][pools[poor].indexOf(take)] = give;
    }

    const p = {};
    ['TZ1','TZ2'].forEach(tz => {
      const pool = pools[tz];
      const avail = pool.filter(isAvail);                  // free all week
      const pref  = avail.filter(n => !prevCR[n]);         // best effort: skip last week's CRs
      const cr0 = pref[0] || avail[0] || pool[0] || '';
      const cr1 = pref.find(n => n !== cr0) || avail.find(n => n !== cr0) || pool.find(n => n !== cr0) || '';
      p[tz] = { pool: pool, cr: [cr0, cr1] };
    });
    plan[wi] = p;
  }

  // The chain is always computed from the FIXED epoch week (gWeek_ = 0, i.e.
  // the week of Mon 2024-01-01). This makes the week-by-week CR history fully
  // deterministic: two different month generations reconstruct the IDENTICAL
  // chain, so the no-consecutive-CR rule holds across month boundaries and a
  // calendar week split over two month tabs gets the same CR pair on both.
  function planForWeek(wi) {
    if (!plan[wi]) for (let w = 0; w <= wi; w++) if (!plan[w]) computeWeek_(w);
    return plan[wi];
  }

  for (let d = 1; d <= nd; d++) {
    const dt = new Date(year, month - 1, d), iso = isoStr_(dt);
    const wi = gWeek_(dt), dow = (dt.getDay() + 6) % 7;
    if (dow >= 5) {                                  // weekend Day shift (06:00 - 18:00 IST)
      const p = weekendPick_(dayPool, leaves, year, month, d, dow);
      s.WK.oncall[d] = p.oncall; s.WK.esc[d] = p.esc;
      addWeekendLieu_(p.oncall, leaves, s.lieu, year, month, d, dow);   // Mon+Tue off for the on-call
      continue;
    }

    const wp = planForWeek(wi);
    const used = {};
    ['TZ1','TZ2'].forEach(tz => {
      const pool = wp[tz].pool, cr = wp[tz].cr;

      // CR pair — fixed for the entire week (chosen from engineers free that week).
      // When nobody is free all week the pair falls back to the pool, so a CR on
      // leave that day is left out of the day rather than shown on their leave.
      s[tz].CR1[d] = cr[0] && !onLeave(cr[0], iso) ? cr[0] : '';
      s[tz].CR2[d] = cr[1] && !onLeave(cr[1], iso) ? cr[1] : '';

      // L2 — one of the CR pair, rotated daily (fall back to the other if on leave)
      let li = (wi + dow) % 2, l2 = cr[li];
      if (!l2 || onLeave(l2, iso)) { const alt = cr[1 - li]; l2 = (alt && !onLeave(alt, iso)) ? alt : ''; }
      s[tz].L2[d] = l2;

      // L1 — anyone from the pool except the CR pair, rotated daily, leave-aware
      const l1pool = pool.filter(p => p !== cr[0] && p !== cr[1] && !onLeave(p, iso));
      const l1seq = rotate_(l1pool, l1pool.length ? (wi + dow) % l1pool.length : 0);
      s[tz].L1[d] = l1seq[0] || '';

      [cr[0], cr[1], s[tz].L1[d]].forEach(n => { if (n) used[n] = true; });
    });
    s.RnD[d] = dayPool.filter(p => !onLeave(p, iso) && !used[p]);
  }
  return s;
}
function buildNightSchedule_(year, month, night, leaves) {
  // NOTE: no CR concept in the shared TZ3 rotation. L1 and L2 are assigned;
  // the remaining present engineers still appear on the sheet (names only,
  // no role tag) via s.REST.
  const nd = daysInMonth_(year, month);
  const pool = night.map(e => e.name), onLeave = (n, iso) => leaves.has(n + '|' + iso);
  const s = { L1:{}, L2:{}, REST:{}, WK:{oncall:{},esc:{}}, lieu: [] };
  for (let d = 1; d <= nd; d++) {
    const dt = new Date(year, month - 1, d), iso = isoStr_(dt);
    const wi = gWeek_(dt), dow = (dt.getDay() + 6) % 7;
    if (dow >= 5) {                                  // weekend Night shift (18:00 - 06:00 IST)
      const p = weekendPick_(pool, leaves, year, month, d, dow);
      s.WK.oncall[d] = p.oncall;
      s.WK.esc[d] = '';   // TZ3: Escalation is NOT auto-assigned — left blank for manual entry
      addWeekendLieu_(p.oncall, leaves, s.lieu, year, month, d, dow);   // Mon+Tue off for the on-call
      continue;
    }
    const present = pool.filter(p => !onLeave(p, iso));
    const seq = rotate_(present, present.length ? (wi + dow) % present.length : 0);
    s.L1[d]=seq[0]||''; s.L2[d]=seq[1]||'';
    s.REST[d]=seq.slice(2);                         // everyone else, listed with no role tag
  }
  return s;
}
// Weekend on-call earns Lieu Leave on the next immediate Monday and Tuesday.
// Adds those two dates to the in-memory leave set (so the generator skips the
// person in ALL weekday roles) and records them for writing to the Leaves tab.
function addWeekendLieu_(name, leaves, lieuOut, year, month, d, dow) {
  if (!name) return;
  const sat = (dow === 6) ? new Date(year, month - 1, d - 1) : new Date(year, month - 1, d);
  for (let off = 2; off <= 3; off++) {                       // Sat+2 = Mon, Sat+3 = Tue
    const dt = new Date(sat.getFullYear(), sat.getMonth(), sat.getDate() + off);
    const key = name + '|' + isoStr_(dt);
    if (!leaves.has(key)) { leaves.add(key); lieuOut.push({ name: name, iso: isoStr_(dt) }); }
  }
}

function weekendPick_(pool, leaves, year, month, d, dow) {
  const sat = (dow === 6) ? new Date(year, month - 1, d - 1) : new Date(year, month - 1, d);
  const sun = new Date(sat.getFullYear(), sat.getMonth(), sat.getDate() + 1);
  const satI = isoStr_(sat), sunI = isoStr_(sun);
  const wi = gWeek_(sat);   // global week of the SATURDAY — a month-boundary weekend gets the same pick on both tabs
  const avail = pool.filter(p => !leaves.has(p + '|' + satI) && !leaves.has(p + '|' + sunI));
  if (!avail.length) return { oncall:'', esc:'' };
  const seq = rotate_(avail, wi % avail.length);
  return { oncall: seq[0] || '', esc: seq[1] || '' };
}

// ===========================================================================
//  WRITERS (bulk)
// ===========================================================================
function writeTeamMonth_(ss, team, prefix, year, month, roster, leaves) {
  const name = prefix + monthName_(month) + ' ' + year;
  if (ss.getSheetByName(name)) return;
  const nd = daysInMonth_(year, month), C0 = 3;
  const s = buildTeamSchedule_(year, month, roster, leaves);
  const lieuCells = planLieu_(ss, s.lieu);                // checks every earned mark has a cell, before any write
  const sh = stagingSheet_(ss, name);
  const R = new Renderer();
  header_(R, year, month, nd, team + ' — ' + monthName_(month) + ' ' + year);

  let r = 3;
  const row = (label, dayMap, oncall) => {
    R.cell(r, 2, label, { bg: UI.band, bold: true });
    for (let d = 1; d <= nd; d++) {
      const v = dayMap[d] || '';
      R.cell(r, C0 + d - 1, v, { bg: cellBg_(v, year, month, d, oncall), fc: v ? fontFor_(colourOf_(v)) : null });
    }
    r++;
  };
  const label = (txt, span) => R.block(r - span, 1, span, 1, txt, { bg: UI.band, bold: true });

  ['TZ1','TZ2'].forEach(tz => {
    row('L1 - ' + team, s[tz].L1, true);
    row('L2 - ' + team, s[tz].L2, true);
    row('CR1 - ' + team, s[tz].CR1, false);
    row('CR2 - ' + team, s[tz].CR2, false);
    label(TZLAB[tz], 4); r++;
  });

  const rndMax = Object.keys(s.RnD).reduce((m, d) => Math.max(m, s.RnD[d].length), 0), rndStart = r;
  for (let i = 0; i < rndMax; i++) {
    const map = {}; for (let d = 1; d <= nd; d++) map[d] = (s.RnD[d] || [])[i] || '';
    row(i === 0 ? 'RnD' : '', map, false);
  }
  if (rndMax) R.block(rndStart, 1, rndMax, 1, 'RnD\n(weekday)', { bg: UI.band, bold: true });

  R.cell(r, 1, '— WEEKEND —', { fc: UI.sep, bold: true }); r++;
  const wkStart = r;
  row(WEEKEND.day.row, s.WK.oncall, false);
  row('Escalation', s.WK.esc, false);
  R.block(wkStart, 1, 2, 1, WEEKEND.day.block, { bg: UI.band, bold: true });

  const ce = roster.filter(e => e.elig === ELIG_CE);
  if (ce.length) {
    r++; const ceStart = r;
    ce.forEach((e, i) => {
      R.cell(r, 2, i === 0 ? 'Cust. Eng.' : '', { bold: true });
      const hex = norm_(e.colour);
      R.cell(r, C0, e.name, { bg: hex, fc: fontFor_(hex) }); r++;
    });
    R.block(ceStart, 1, ce.length, 1, 'Customer\nEngagement\n(excluded)', { bg: UI.band, bold: true });
  }

  R.flush(sh, C0, nd);
  finishGrid_(sh, R.maxR, nd, C0);
  publish_(ss, sh, name, lieuCells);
}

function writeNightMonth_(ss, year, month, night, leaves) {
  const name = TAB.tz3 + monthName_(month) + ' ' + year;
  if (ss.getSheetByName(name)) return;
  const nd = daysInMonth_(year, month), C0 = 3;
  const s = buildNightSchedule_(year, month, night, leaves);
  const lieuCells = planLieu_(ss, s.lieu);                // checks every earned mark has a cell, before any write
  const sh = stagingSheet_(ss, name);
  const R = new Renderer();
  header_(R, year, month, nd, 'Shared TZ3 (NLK) — ' + monthName_(month) + ' ' + year);

  let r = 3;
  const row = (label, dayMap, oncall) => {
    R.cell(r, 2, label, { bg: UI.bandAlt, bold: true });
    for (let d = 1; d <= nd; d++) {
      const v = dayMap[d] || '';
      R.cell(r, C0 + d - 1, v, { bg: cellBg_(v, year, month, d, oncall), fc: v ? fontFor_(colourOf_(v)) : null });
    }
    r++;
  };
  const start = r;
  row('L1', s.L1, true); row('L2', s.L2, true);
  // Remaining engineers: names only — no CR (or any) role tag in TZ3
  const restMax = Object.keys(s.REST).reduce((m, d) => Math.max(m, (s.REST[d] || []).length), 0);
  for (let i = 0; i < restMax; i++) {
    const map = {}; for (let d = 1; d <= nd; d++) map[d] = (s.REST[d] || [])[i] || '';
    row('', map, false);
  }
  R.block(start, 1, 2 + restMax, 1, TZLAB.TZ3, { bg: UI.bandAlt, bold: true });

  R.cell(r, 1, '— WEEKEND —', { fc: UI.sep, bold: true }); r++;
  const wk = r;
  row(WEEKEND.night.row, s.WK.oncall, false); row('Escalation', s.WK.esc, false);
  R.block(wk, 1, 2, 1, WEEKEND.night.block, { bg: UI.bandAlt, bold: true });

  r++; const poolStart = r;
  night.forEach((e, i) => {
    R.cell(r, 2, i === 0 ? 'NLK pool' : '', { bold: true });
    const hex = norm_(e.colour);
    R.cell(r, C0, e.name + '  (' + e.team + ')', { bg: hex, fc: fontFor_(hex) }); r++;
  });
  if (night.length) R.block(poolStart, 1, night.length, 1, 'Night pool\n(both teams)', { bg: UI.bandAlt, bold: true });

  R.flush(sh, C0, nd);
  finishGrid_(sh, R.maxR, nd, C0);
  publish_(ss, sh, name, lieuCells);
}

// A month is rendered under a staging name and takes its real name only once
// complete, so a failed run never leaves a tab that makes nextMonthFor_() skip
// the month. A staging tab left by an earlier failed run is discarded.
function stagingSheet_(ss, name) {
  const stale = ss.getSheetByName(name + STAGING);
  if (stale) ss.deleteSheet(stale);
  return ss.insertSheet(name + STAGING);
}
// Marks the earned Lieu Leave, then gives the tab its real name. A retry after a
// failure here is safe: a mark already written reads as leave and is not added again.
function publish_(ss, sh, name, lieuCells) {
  applyLieuToLeavesTab_(ss, lieuCells);
  SpreadsheetApp.flush();
  sh.setName(name);
}

function header_(R, year, month, nd, title) {
  R.cell(1, 1, title, { bg: UI.header, fc: UI.headerTxt, bold: true });
  const dows = ['M','T','W','T','F','S','S'];
  for (let d = 1; d <= nd; d++) {
    const dt = new Date(year, month - 1, d), wd = dt.getDay();
    const wkBg = wd === 6 ? WK.satHdr : (wd === 0 ? WK.sunHdr : null);
    R.cell(1, 2 + d, d, { bg: wkBg || UI.header, fc: wkBg ? '#000000' : UI.headerTxt, bold: true });
    R.cell(2, 2 + d, dows[(dt.getDay() + 6) % 7], { bg: wkBg });
  }
}

function cellBg_(v, year, month, d, oncall) {
  if (v) { const c = colourOf_(v); return c ? norm_(c) : null; }
  const wd = new Date(year, month - 1, d).getDay();
  if (wd === 6) return WK.satBody;
  if (wd === 0) return WK.sunBody;
  if (oncall) return UI.warn;
  return null;
}

function finishGrid_(sh, lastRow, nd, C0) {
  sh.setColumnWidth(1, SIZE.rotName);
  sh.setColumnWidth(2, SIZE.rotRole);
  sh.setColumnWidths(C0, nd, SIZE.rotDay);
  sh.setRowHeights(1, lastRow, SIZE.rotRow);
  sh.setFrozenRows(2); sh.setFrozenColumns(2);
}

var _ROSTER_CACHE = null;
// Reads BOTH teams from the "Engineer Details" tab: Name, Eligibility, NLK and
// the colour taken from each Name cell's background. Cached per execution.
function rosterFromSheet_(ss) {
  if (_ROSTER_CACHE) return _ROSTER_CACHE;
  ss = ss || SpreadsheetApp.getActiveSpreadsheet();
  const res = { Apollo: [], Artemis: [], colour: {} };
  const sh = ss.getSheetByName(TAB.details);
  if (sh) {
    const last = sh.getLastRow();
    if (last >= 3) {
      [['Apollo', 1], ['Artemis', 5]].forEach(function (pair) {
        const team = pair[0], c0 = pair[1];
        const vals = sh.getRange(3, c0, last - 2, 3).getValues();
        const bgs  = sh.getRange(3, c0, last - 2, 1).getBackgrounds();   // colour = Name cell fill
        vals.forEach(function (row, i) {
          const name = String(row[0] || '').trim();
          if (!name) return;
          const colour = bgs[i][0] || '#ffffff';
          res[team].push({ name: name, elig: String(row[1] || ELIG_ROT).trim(),
                           nlk: String(row[2] || 'No').trim(), colour: colour, team: team });
          res.colour[name] = colour;
        });
      });
    }
  }
  _ROSTER_CACHE = res;
  return res;
}

function colourOf_(name) {
  const map = rosterFromSheet_().colour;
  return map[String(name).replace(/\s*\(.*\)\s*$/, '').trim()] || null;
}
function norm_(hex) {
  let h = ('' + (hex == null ? '' : hex)).trim().replace(/^#/, '');
  if (h.length === 8) h = h.slice(2);                 // ARGB (e.g. FF34A853) → drop alpha
  if (h.length === 3) h = h.replace(/(.)/g, '$1$1');  // #abc → #aabbcc
  if (!/^[0-9a-fA-F]{6}$/.test(h)) h = 'ffffff';       // fallback for anything unexpected
  return '#' + h;
}
function fontFor_(hex) {
  const h = norm_(hex).slice(1);                       // always 'rrggbb'
  const r = parseInt(h.substr(0,2),16), g = parseInt(h.substr(2,2),16), b = parseInt(h.substr(4,2),16);
  return (0.299*r + 0.587*g + 0.114*b) < 140 ? '#ffffff' : '#000000';
}

// ===========================================================================
//  READERS / UTIL
// ===========================================================================
function readRoster_(ss, team) {
  return rosterFromSheet_(ss)[team] || [];
}
// The Leaves tab's column (1-based) for each ISO date, read from its month band
// (row 1) and day numbers (row 3).
function leaveColumns_(v) {
  const bands = v[0] || [], dayRow = v[2] || [], colByIso = {};
  let cm = null, cy = null;
  for (let c = 1; c < bands.length; c++) {
    const b = bands[c];
    if (b) {
      if (b instanceof Date) { cm = b.getMonth() + 1; cy = b.getFullYear(); }   // Sheets coerced "June 2026" → a date
      else { const p = String(b).trim().split(/\s+/); cm = monthIdx_(p[0]); cy = parseInt(p[1], 10); }
    }
    if (cm && dayRow[c]) colByIso[isoStr_(new Date(cy, cm - 1, dayRow[c]))] = c + 1;
  }
  return colByIso;
}

// Where each 'Lieu Leave' mark (earned by weekend on-call) goes on the Leaves
// tab. Throws, before anything is written, if a mark has no cell (an engineer
// not on the tab, or a date beyond it), so earned leave is never dropped; a
// cell already holding a value (e.g. Annual) is left as it is.
function planLieu_(ss, lieu) {
  if (!lieu || !lieu.length) return [];
  const sh = ss.getSheetByName(TAB.leaves);
  if (!sh) throw new Error('There is no "' + TAB.leaves + '" tab to mark the earned Lieu Leave on.');
  const v = sh.getDataRange().getValues(), colByIso = leaveColumns_(v);
  const rowByName = {};
  for (let r = 3; r < v.length; r++) { const nm = String(v[r][0] || '').trim(); if (nm && !(nm in rowByName)) rowByName[nm] = r + 1; }
  const missing = [], cells = [];
  lieu.forEach(function (x) {
    const rr = rowByName[x.name], cc = colByIso[x.iso];
    if (!rr || !cc) { missing.push(x.name + ' on ' + x.iso); return; }
    if (!v[rr - 1][cc - 1]) cells.push({ r: rr, c: cc });
  });
  if (missing.length) {
    throw new Error('Earned Lieu Leave has no cell on the "' + TAB.leaves + '" tab: ' + missing.join(', ') +
                    '. Run "ABT Rotation > Extend Leaves tab", then generate again.');
  }
  return cells;
}

// Writes the planned 'Lieu Leave' marks, so they are visible, coloured by the
// existing conditional formatting, and picked up by readLeaves_() later.
function applyLieuToLeavesTab_(ss, cells) {
  if (!cells || !cells.length) return;
  const sh = ss.getSheetByName(TAB.leaves);
  cells.forEach(function (x) { sh.getRange(x.r, x.c).setValue('Lieu Leave'); });
}

function readLeaves_(ss) {
  const set = new Set(), sh = ss.getSheetByName(TAB.leaves);
  if (!sh) return set;
  const snap = snapshotLeaves_(sh);
  Object.keys(snap).forEach(n => Object.keys(snap[n]).forEach(iso => set.add(n + '|' + iso)));
  return set;
}
// Every leave mark on the Leaves tab, by name then ISO date. A failed read is
// not caught: an empty result would let a rebuild drop every mark and let
// generation schedule people who are on leave.
function snapshotLeaves_(sh) {
  const out = {}, v = sh.getDataRange().getValues(), colIso = [];
  const colByIso = leaveColumns_(v);
  Object.keys(colByIso).forEach(iso => { colIso[colByIso[iso] - 1] = iso; });
  for (let r = 3; r < v.length; r++) {
    const nm = String(v[r][0] || '').trim(); if (!nm) continue;
    out[nm] = out[nm] || {};
    for (let c = 1; c < v[r].length; c++) if (v[r][c] && colIso[c]) out[nm][colIso[c]] = v[r][c];
  }
  return out;
}
function allEngineers_(ss) {
  const r = rosterFromSheet_(ss);
  return ['Apollo','Artemis'].reduce((a, t) => a.concat(r[t].map(e => ({ name:e.name, colour:e.colour, team:t }))), []);
}
function leavesRange_(ss) {
  const now = new Date(); const startY = now.getFullYear(), startM = now.getMonth() + 1;
  let endY = startY, endM = 12;
  const latest = latestRotationMonth_(ss);
  if (latest && (latest.year * 12 + latest.month) > (endY * 12 + endM)) { endY = latest.year; endM = latest.month; }
  // Reach the month after the next one any rotation will generate, so its leave
  // can be marked before it is generated (and its month-end lieu has a cell).
  [TAB.artemis, TAB.apollo, TAB.tz3].forEach(p => {
    const n = nextMonthFor_(ss, p), k = n.year * 12 + n.month + 1;
    if (k > endY * 12 + endM) { endY = Math.floor((k - 1) / 12); endM = ((k - 1) % 12) + 1; }
  });
  const out = []; let y = startY, m = startM;
  while (y * 12 + m <= endY * 12 + endM) { out.push({ year:y, month:m }); m++; if (m > 12) { m = 1; y++; } }
  return out;
}
function latestRotationMonth_(ss) {
  let best = null;
  ss.getSheets().forEach(sh => {
    const n = sh.getName();
    if (n.slice(-STAGING.length) === STAGING) return;     // a month still being written
    [TAB.artemis, TAB.apollo, TAB.tz3].forEach(p => {
      if (n.indexOf(p) === 0) {
        const rest = n.substring(p.length).trim().split(' ');
        const mo = monthIdx_(rest[0]), yr = parseInt(rest[1], 10);
        if (mo > 0 && yr) { const k = yr * 12 + mo; if (!best || k > best.year * 12 + best.month) best = { year:yr, month:mo }; }
      }
    });
  });
  return best;
}
function daysOf_(months) {
  const dows = ['Mon','Tue','Wed','Thu','Fri','Sat','Sun'], cols = [];
  months.forEach(m => {
    const nd = daysInMonth_(m.year, m.month);
    for (let d = 1; d <= nd; d++) {
      const dt = new Date(m.year, m.month - 1, d);
      cols.push({ year:m.year, month:m.month, day:d, iso:isoStr_(dt), dow:dows[(dt.getDay()+6)%7] });
    }
  });
  return cols;
}
function rotate_(a, n) { if (!a.length) return []; n = ((n % a.length) + a.length) % a.length; return a.slice(n).concat(a.slice(0, n)); }
function daysInMonth_(y, m) { return new Date(y, m, 0).getDate(); }
function isoStr_(d) { return d.getFullYear() + '-' + ('0'+(d.getMonth()+1)).slice(-2) + '-' + ('0'+d.getDate()).slice(-2); }
// Global week serial: whole weeks since Monday 2024-01-01. Same value for every
// day (Mon–Sun) of a calendar week, and it NEVER resets — this is what keeps the
// rotation advancing fairly across months instead of repeating the same people
// in the same week-slot of every month.
function gWeek_(d) {
  const t = Date.UTC(d.getFullYear(), d.getMonth(), d.getDate());
  return Math.floor((t - Date.UTC(2024, 0, 1)) / (7 * 864e5));
}
// Mon–Fri ISO dates of a global week (the true calendar week, even if it spans
// two months) — used for leave-aware CR-pair selection.
function weekdaysOfGWeek_(gw) {
  const out = [];
  for (let i = 0; i < 5; i++) {
    const t = new Date(Date.UTC(2024, 0, 1) + (gw * 7 + i) * 864e5);
    out.push(t.getUTCFullYear() + '-' + ('0' + (t.getUTCMonth() + 1)).slice(-2) + '-' + ('0' + t.getUTCDate()).slice(-2));
  }
  return out;
}
const MONTHS = ['January','February','March','April','May','June','July','August','September','October','November','December'];
function monthName_(m) { return MONTHS[m - 1]; }
function monthIdx_(n) { return MONTHS.indexOf(n) + 1; }