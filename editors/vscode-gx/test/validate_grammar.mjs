#!/usr/bin/env node
// vscode-gx validation suite (run with `npm test`):
//   1. JSON validity of package.json, language-configuration.json and syntaxes/gx.tmLanguage.json
//   2. Oniguruma compilation of every match/begin/end/while regex + include reference resolution
//   3. language-configuration regex compilation + folding/indent behavior samples
//   4. package.json contribution consistency (commands <-> src, breakpoints, $gx problemMatcher, settings, debuggers)
//   5. TextMate tokenization of a 4-zone fixture and every .gx file in the gx repo (stub + real source.go grammar)
//   6. Unit tests for the pure helpers in src/paths.ts (bundled on the fly with esbuild)
//   7. Clean `tsc --noEmit` + esbuild bundle (0 errors, 0 warnings)

import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const require = createRequire(import.meta.url);
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const repoRoot = path.resolve(root, '..', '..');

let failures = 0;
let passes = 0;
const section = (name) => console.log(`\n▶ ${name}`);
function check(cond, msg) {
  if (cond) {
    passes++;
  } else {
    failures++;
    console.error(`  ✗ ${msg}`);
  }
  return cond;
}
function ok(msg) {
  console.log(`  ✓ ${msg}`);
}

function readJSON(rel) {
  const file = path.join(root, rel);
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'));
  } catch (err) {
    check(false, `${rel}: invalid JSON: ${err.message}`);
    return undefined;
  }
}

// ---------------------------------------------------------------------------------------------
section('1. JSON validity');
const pkg = readJSON('package.json');
const langCfg = readJSON('language-configuration.json');
const grammar = readJSON('syntaxes/gx.tmLanguage.json');
if (!pkg || !langCfg || !grammar) {
  console.error('\nFATAL: cannot continue without valid JSON');
  process.exit(1);
}
ok('package.json, language-configuration.json, syntaxes/gx.tmLanguage.json parse');

// ---------------------------------------------------------------------------------------------
section('2. Grammar regex compilation (Oniguruma) & include resolution');
const oniguruma = require('vscode-oniguruma');
const vsctm = require('vscode-textmate');
const wasmBin = fs.readFileSync(require.resolve('vscode-oniguruma/release/onig.wasm')).buffer;
await oniguruma.loadWASM(wasmBin);

let regexCount = 0;
const includes = [];
function walk(node, where) {
  if (Array.isArray(node)) {
    node.forEach((n, i) => walk(n, `${where}[${i}]`));
    return;
  }
  if (!node || typeof node !== 'object') {
    return;
  }
  for (const key of ['match', 'begin', 'end', 'while']) {
    if (typeof node[key] === 'string') {
      regexCount++;
      try {
        const scanner = new oniguruma.OnigScanner([node[key]]);
        scanner.dispose?.();
      } catch (err) {
        check(false, `${where}.${key}: regex does not compile: ${node[key]} (${err.message ?? err})`);
      }
    }
  }
  if (typeof node.include === 'string') {
    includes.push({ include: node.include, where });
  }
  for (const key of ['captures', 'beginCaptures', 'endCaptures', 'whileCaptures']) {
    if (node[key]) {
      for (const k of Object.keys(node[key])) {
        check(/^\d+$/.test(k), `${where}.${key}: capture key "${k}" is not numeric`);
      }
    }
  }
  if (('begin' in node) !== ('end' in node || 'while' in node)) {
    check(false, `${where}: begin rule without end/while (or vice versa)`);
  }
  for (const [k, v] of Object.entries(node)) {
    if (typeof v === 'object') {
      walk(v, `${where}.${k}`);
    }
  }
}
walk(grammar, 'grammar');
for (const { include, where } of includes) {
  if (include.startsWith('#')) {
    check(include.slice(1) in grammar.repository, `${where}: unresolved include ${include}`);
  } else {
    check(['$self', '$base', 'source.go'].includes(include), `${where}: unexpected external include ${include}`);
  }
}
check(grammar.scopeName === 'source.gx', 'grammar scopeName is source.gx');
check(includes.some((i) => i.include === 'source.go'), 'grammar embeds source.go');
ok(`${regexCount} regexes compiled, ${includes.length} includes resolved`);

// ---------------------------------------------------------------------------------------------
section('3. language-configuration regexes & behavior');
const jsRe = (src, label) => {
  try {
    return new RegExp(src);
  } catch (err) {
    check(false, `${label}: invalid JS RegExp: ${err.message}`);
    return /$^/;
  }
};
const foldStart = jsRe(langCfg.folding.markers.start, 'folding.markers.start');
const foldEnd = jsRe(langCfg.folding.markers.end, 'folding.markers.end');
const incIndent = jsRe(langCfg.indentationRules.increaseIndentPattern, 'increaseIndentPattern');
const decIndent = jsRe(langCfg.indentationRules.decreaseIndentPattern, 'decreaseIndentPattern');
jsRe(langCfg.wordPattern, 'wordPattern');
langCfg.onEnterRules.forEach((r, i) => {
  jsRe(r.beforeText, `onEnterRules[${i}].beforeText`);
  if (r.afterText) {
    jsRe(r.afterText, `onEnterRules[${i}].afterText`);
  }
});
const foldCases = [
  ['\t<style>', 'start'],
  ['\t</style>', 'end'],
  ['\t\t<VBox gap=8 expand="h">', 'start'],
  ['\t\t</VBox>', 'end'],
  ['\t\t<Label text={u.x()} />', 'none'],
  ['\t\t<ProgressBar', 'start'],
  ['\t\t\texpand="h" />', 'end'],
  ['\t\t/>', 'end'],
  ['\t@if isDanger {', 'start'],
  ['\t@show u.Open.Get() {', 'start'],
  ['\t@for (item of u.items(); track item.ID) {', 'start'],
  ['\t@switch u.mode() {', 'start'],
  ['\t@key u.k() {', 'start'],
  ['\t}', 'end'],
  ['\t} @else {', 'none'],
  ['\t\t.card {', 'start'],
  ['component (u *A) A() state {', 'start'],
  ['import (', 'start'],
  ['\t<tk.TTabs model:Selected={u.tab}>', 'start'],
  ['\t<:Bar let:ctx>', 'start'],
  ['\t</:Bar>', 'end'],
];
for (const [line, want] of foldCases) {
  const got = foldStart.test(line) ? 'start' : foldEnd.test(line) ? 'end' : 'none';
  check(got === want, `folding ${JSON.stringify(line)}: want ${want}, got ${got}`);
}
check(incIndent.test('\t<VBox gap=8>'), 'increaseIndent after open tag');
check(!incIndent.test('\t<Label text="x" />'), 'no increaseIndent after self-closing tag');
check(incIndent.test('\t@if x {'), 'increaseIndent after directive brace');
check(incIndent.test('\t@show u.Open.Get() {'), 'increaseIndent after @show brace');
check(decIndent.test('\t</VBox>') && decIndent.test('\t}'), 'decreaseIndent on closers');
check(
  ['{', '"', '/*'].every((o) => langCfg.autoClosingPairs.some((p) => p.open === o)) &&
    langCfg.autoClosingPairs.some((p) => p.open === '<style>' && p.close === '</style>'),
  'autoClosingPairs cover braces, strings, block comments, <style>',
);
check(langCfg.comments.lineComment === '//' && langCfg.comments.blockComment[0] === '/*', 'comment tokens');
ok(`${foldCases.length} folding samples checked`);

// ---------------------------------------------------------------------------------------------
section('4. package.json contribution consistency');
const c = pkg.contributes;
check(`${pkg.publisher}.${pkg.name}` === 'gradii.vscode-gx', 'extension ID is gradii.vscode-gx');
check(pkg.displayName === 'gx — Godot Go Signal UI (.gx)', 'displayName is gx — Godot Go Signal UI (.gx)');
check(pkg.icon === 'images/icon.png' && fs.existsSync(path.join(root, pkg.icon)), 'extension icon images/icon.png exists');
if (pkg.icon && fs.existsSync(path.join(root, pkg.icon))) {
  const png = fs.readFileSync(path.join(root, pkg.icon));
  check(
    png.length > 24 &&
      png[0] === 0x89 &&
      png[1] === 0x50 &&
      png[2] === 0x4e &&
      png[3] === 0x47 &&
      png.readUInt32BE(16) === 256 &&
      png.readUInt32BE(20) === 256,
    'images/icon.png is a valid 256x256 PNG',
  );
}
check(pkg.main === './dist/extension.js', 'main is ./dist/extension.js');
const lang = c.languages.find((l) => l.id === 'gx');
check(lang && lang.extensions.includes('.gx'), 'language gx registered for .gx');
check(lang && fs.existsSync(path.join(root, lang.configuration)), 'language configuration file exists');
check(
  lang?.icon?.dark &&
    lang?.icon?.light &&
    fs.existsSync(path.join(root, lang.icon.dark)) &&
    fs.existsSync(path.join(root, lang.icon.light)) &&
    fs.readFileSync(path.join(root, lang.icon.dark), 'utf8').includes('<svg') &&
    fs.readFileSync(path.join(root, lang.icon.light), 'utf8').includes('<svg'),
  'language gx contributes dark & light SVG file icons',
);
const gram = c.grammars.find((g) => g.language === 'gx');
check(gram && gram.scopeName === grammar.scopeName, 'grammar contribution scopeName matches');
check(gram && fs.existsSync(path.join(root, gram.path)), 'grammar file exists');
check(c.breakpoints?.some((b) => b.language === 'gx'), 'breakpoints enabled for language gx');

const srcText = fs
  .readdirSync(path.join(root, 'src'))
  .filter((f) => f.endsWith('.ts'))
  .map((f) => fs.readFileSync(path.join(root, 'src', f), 'utf8'))
  .join('\n');
const registered = new Set([...srcText.matchAll(/(?:cmd|registerCommand)\(\s*'(gx\.[A-Za-z0-9.]+)'/g)].map((m) => m[1]));
const contributed = new Set(c.commands.map((x) => x.command));
for (const id of [
  'gx.openCompanionGo',
  'gx.openGeneratedGo',
  'gx.generateWorkspace',
  'gx.debugComponentTest',
  'gx.debugGodot48',
  'gx.restartServer',
]) {
  check(contributed.has(id), `command ${id} contributed`);
}
for (const id of contributed) {
  check(registered.has(id), `contributed command ${id} is registered in src/`);
}
for (const id of registered) {
  check(contributed.has(id), `registered command ${id} is contributed in package.json`);
}
for (const [menu, items] of Object.entries(c.menus)) {
  for (const item of items) {
    check(contributed.has(item.command), `menus.${menu} references known command ${item.command}`);
  }
}
for (const kb of c.keybindings ?? []) {
  check(contributed.has(kb.command), `keybinding references known command ${kb.command}`);
}

const props = c.configuration.properties;
const wantDefaults = {
  'gx.lsp.path': 'gx',
  'gx.lsp.goplsPath': 'gopls',
  'gx.lsp.generateOnSave': true,
  'gx.godot.executable': '',
  'gx.inlayHints.enabled': true,
};
for (const [k, v] of Object.entries(wantDefaults)) {
  check(props[k] && props[k].default === v, `setting ${k} defaults to ${JSON.stringify(v)}`);
}
const usedSettings = new Set(
  [...srcText.matchAll(/get<[^>]+>\(\s*'([A-Za-z.]+)'/g)].map((m) => (m[1].startsWith('gx.') ? m[1] : `gx.${m[1]}`)),
);
for (const s of usedSettings) {
  if (s.startsWith('gx.alternateTools')) {
    continue;
  }
  check(s in props, `setting read in src (${s}) is declared in package.json`);
}

// $gx problem matcher
const pm = c.problemMatchers.find((p) => p.name === 'gx');
check(pm && pm.owner === 'gx', '$gx problemMatcher contributed');
if (pm) {
  const re = jsRe(pm.pattern.regexp, '$gx regexp');
  const cases = [
    ['tkit/tabs.gx:51:12: [GX1002] signal mutated in tracked read', 'tkit/tabs.gx', '51', '12', 'GX1002', 'signal mutated in tracked read'],
    ['/abs/app/gallery.gx:7: unexpected template content near "x"', '/abs/app/gallery.gx', '7', undefined, undefined, 'unexpected template content near "x"'],
    ['meter_card.go:31:5: [GX1001] .Get() in setup', 'meter_card.go', '31', '5', 'GX1001', '.Get() in setup'],
    ['C:/w/app/view.gx:3:1: [GX1007] slice signal', 'C:/w/app/view.gx', '3', '1', 'GX1007', 'slice signal'],
    ['./tabs_gx.go:88:2: undefined: foo', './tabs_gx.go', '88', '2', undefined, 'undefined: foo'],
  ];
  for (const [line, file, ln, col, code, msg] of cases) {
    const m = re.exec(line);
    check(
      m &&
        m[pm.pattern.file] === file &&
        m[pm.pattern.line] === ln &&
        m[pm.pattern.column] === col &&
        m[pm.pattern.code] === code &&
        m[pm.pattern.message] === msg,
      `$gx matches ${JSON.stringify(line)} -> ${JSON.stringify(m && m.slice(1))}`,
    );
  }
  check(!re.exec('ok  \tgithub.com/gradii/gx/tkit\t0.412s'), '$gx ignores go test ok lines');
}
const panicPm = c.problemMatchers.find((p) => p.name === 'gx-panic');
if (check(panicPm, '$gx-panic problemMatcher contributed')) {
  const m = jsRe(panicPm.pattern.regexp, '$gx-panic regexp').exec('\t/src/tkit/tabs.gx:51 +0x1c');
  check(m && m[1] === '/src/tkit/tabs.gx' && m[2] === '51', '$gx-panic matches Go stack frame in .gx');
}

// debuggers
const dbg = c.debuggers.find((d) => d.type === 'gx-godot');
check(dbg && dbg.initialConfigurations?.length > 0, 'gx-godot debugger with initialConfigurations');
const lldbDbg = c.debuggers.find((d) => d.type === 'gx-lldb-dap');
check(lldbDbg, 'gx-lldb-dap built-in debugger contributed');
check(pkg.activationEvents.includes('onDebugResolve:gx-godot'), 'activation onDebugResolve:gx-godot');
check(pkg.activationEvents.includes('onDebugResolve:gx-lldb-dap'), 'activation onDebugResolve:gx-lldb-dap');
check(srcText.includes("registerDebugConfigurationProvider("), 'DebugConfigurationProvider registered');
check(srcText.includes("registerDebugAdapterDescriptorFactory("), 'DebugAdapterDescriptorFactory registered');
for (const t of ['gxWidget', 'gxComponent', 'gxDirective', 'gxStyleClass', 'gxToken', 'gxEvent', 'gxSlot']) {
  check(c.semanticTokenTypes.some((x) => x.id === t), `semantic token type ${t} declared`);
  check(t in c.semanticTokenScopes[0].scopes, `semantic token ${t} mapped to TextMate scopes`);
}
const deps = Object.keys(pkg.dependencies ?? {});
check(deps.length === 1 && deps[0] === 'vscode-languageclient', 'only runtime dependency is vscode-languageclient');
check(
  fs.readFileSync(path.join(root, '.gitignore'), 'utf8').split(/\r?\n/).includes('node_modules/'),
  '.gitignore ignores node_modules/',
);
ok(`${contributed.size} commands, ${Object.keys(props).length} settings, problem matchers & debugger validated`);

// ---------------------------------------------------------------------------------------------
section('5. Tokenization (vscode-textmate)');
function findRealGoGrammar() {
  const env = process.env.GX_GO_GRAMMAR;
  const rel = path.join('extensions', 'go', 'syntaxes', 'go.tmLanguage.json');
  const candidates = [
    env,
    `/Applications/Visual Studio Code.app/Contents/Resources/app/${rel}`,
    `/Applications/Visual Studio Code - Insiders.app/Contents/Resources/app/${rel}`,
    `/Applications/VSCodium.app/Contents/Resources/app/${rel}`,
    `/Applications/Cursor.app/Contents/Resources/app/${rel}`,
    `/usr/share/code/resources/app/${rel}`,
    `/usr/lib/code/${rel}`,
    `/snap/code/current/usr/share/code/resources/app/${rel}`,
    process.env.LOCALAPPDATA ? path.join(process.env.LOCALAPPDATA, 'Programs', 'Microsoft VS Code', 'resources', 'app', rel) : undefined,
  ];
  return candidates.find((p) => p && fs.existsSync(p));
}

async function makeRegistry(goGrammarPath) {
  const onigLib = Promise.resolve({
    createOnigScanner: (patterns) => new oniguruma.OnigScanner(patterns),
    createOnigString: (s) => new oniguruma.OnigString(s),
  });
  return new vsctm.Registry({
    onigLib,
    loadGrammar: async (scopeName) => {
      const file =
        scopeName === 'source.gx'
          ? path.join(root, 'syntaxes', 'gx.tmLanguage.json')
          : scopeName === 'source.go'
            ? goGrammarPath
            : undefined;
      if (!file) {
        return null;
      }
      return vsctm.parseRawGrammar(fs.readFileSync(file, 'utf8'), file);
    },
  });
}

function tokenize(g, text) {
  let stack = vsctm.INITIAL;
  const lines = text.split(/\r?\n/);
  const out = [];
  for (const line of lines) {
    const r = g.tokenizeLine(line, stack, 1000);
    check(!r.stoppedEarly, `tokenization stopped early (time limit) on ${JSON.stringify(line)}`);
    out.push({ line, tokens: r.tokens });
    stack = r.ruleStack;
  }
  return { lines: out, depth: stack.depth };
}

function scopesAt(tok, lineNeedle, sub, nth = 0) {
  const row = tok.lines.find((l) => l.line.includes(lineNeedle));
  if (!row) {
    return undefined;
  }
  let idx = -1;
  for (let i = 0; i <= nth; i++) {
    idx = row.line.indexOf(sub, idx + 1);
    if (idx < 0) {
      return undefined;
    }
  }
  const t = row.tokens.find((t) => t.startIndex <= idx && idx < t.endIndex);
  return t?.scopes;
}

const fixture = fs.readFileSync(path.join(root, 'test', 'testdata', 'sample.gx'), 'utf8');
const expectations = [
  // Zone 1
  ['package hud', 'hud', 'entity.name.type.package.go'],
  ['import "fmt"', 'import', 'keyword.control.import.go'],
  ['import "fmt"', '"fmt"', 'string.quoted.double.go'],
  ['tk "github.com', 'tk', 'entity.alias.import.go'],
  ['Block comments span', 'Block', 'comment.block.gx'],
  ['component (u *MeterCard)', 'component', 'storage.type.component.gx'],
  ['component (u *MeterCard)', '(u', 'meta.receiver.gx'],
  ['component (u *MeterCard)', 'u *', 'variable.parameter.receiver.gx'],
  ['component (u *MeterCard)', 'MeterCard)', 'entity.name.type.go'],
  ['component (u *MeterCard)', 'MeterCard[', 'entity.name.function.component.gx'],
  ['component (u *MeterCard)', 'T any', 'entity.name.type.parameter.gx'],
  ['in Title: string', 'in', 'storage.modifier.parameter.in.gx'],
  ['in Title: string', 'Title', 'variable.parameter.gx'],
  ['in Title: string', '"Reactor"', 'meta.parameter.input.gx'],
  ['model Level', 'model', 'storage.modifier.parameter.model.gx'],
  ['out Triggered', 'out', 'storage.modifier.parameter.out.gx'],
  ['out Triggered', 'Triggered', 'entity.name.function.event.gx'],
  ['out Triggered', 'level', 'variable.parameter.gx'],
  ['slot Footer,', 'Footer', 'entity.name.tag.slot.gx'],
  [') state {', 'state', 'storage.modifier.state.gx'],
  ['//gx:ignore GX1002', 'gx:ignore', 'keyword.other.directive.ignore.gx'],
  ['//gx:ignore GX1002', 'GX1002', 'constant.other.rule-code.gx'],
  ['component Small()', 'Small', 'entity.name.function.component.gx'],
  // Zone 2
  ['<style>', 'style', 'entity.name.tag.style.gx'],
  ['.card {', 'card', 'entity.other.attribute-name.class.css'],
  ['padding: 12 16;', 'padding', 'support.type.property-name.css'],
  ['padding: 12 16;', '12', 'constant.numeric.gx'],
  ['bg: $surface.card;', '$surface', 'variable.other.constant.token.gx'],
  ['bg: $surface.card;', 'surface', 'support.constant.token.surface.gx'],
  ['border: 1 $border.default;', 'border.default', 'support.constant.token.border.gx'],
  ['shadow: 0 2 8', 'shadow', 'support.type.property-name.css'],
  ['shadow: 0 2 8', '#00000080', 'constant.other.color.rgb-value.hex.css'],
  ['nine-slice: "panel_card"', 'nine-slice', 'support.type.property-name.css'],
  ['nine-slice: "panel_card"', '"panel_card"', 'string.quoted.double'],
  ['nine-slice-center: true;', 'nine-slice-center', 'support.type.property-name.css'],
  ['nine-slice-stretch: tile tile-fit;', 'nine-slice-stretch', 'support.type.property-name.css'],
  ['nine-slice-stretch: tile tile-fit;', 'tile-fit', 'support.constant.property-value.css'],
  ['nine-slice-tint: $surface.card;', 'nine-slice-tint', 'support.type.property-name.css'],
  ['&:hover', '&', 'entity.name.tag.nesting.css'],
  ['&:hover', 'hover', 'entity.other.attribute-name.pseudo-class.css'],
  ['&:hover', 'border-color', 'support.type.property-name.css'],
  ['&:hover', 'tint', 'support.type.property-name.css'],
  ['&:pressed', 'pressed', 'entity.other.attribute-name.pseudo-class.css'],
  ['&:pressed', '#1E2230', 'constant.other.color.rgb-value.hex.css'],
  ['.danger {', 'danger;', 'support.constant.token.status.gx'],
  ['.danger {', '$text', 'variable.other.constant.token.gx'],
  ['.heading {', 'font-size', 'support.type.property-name.css'],
  ['.heading {', 'bold', 'support.type.property-name.css'],
  ['.heading {', 'true', 'constant.language.boolean.gx'],
  ['.heading {', 'min-size', 'support.type.property-name.css'],
  ['// style comment', 'style comment', 'comment.line.double-slash.gx'],
  // Zone 3
  ['@let isDanger', '@let', 'keyword.control.directive.let.gx'],
  ['@let isDanger', 'isDanger', 'variable.other.readwrite.let.gx'],
  ['@let isDanger', 'u.Level', 'meta.embedded.expression.go'],
  ['@let title: string', 'string', 'meta.directive.let.gx'],
  ['@let title: string', 'title', 'variable.other.readwrite.let.gx'],
  ['<Panel class="card"', 'Panel', 'entity.name.tag.widget.gx'],
  ['<Panel class="card"', 'class=', 'entity.other.attribute-name.gx'],
  ['<Panel class="card"', '"card"', 'string.quoted.double.gx'],
  ['<Panel class="card"', 'class:', 'storage.modifier.attribute.class.gx', 0],
  ['<Panel class="card"', 'danger', 'entity.other.attribute-name.gx'],
  ['<VBox gap=8', 'VBox', 'entity.name.tag.widget.gx'],
  ['<VBox gap=8', '8', 'constant.numeric.gx'],
  ['@tween:value', 'tween', 'keyword.other.directive.tween.gx'],
  ['@tween:value', 'value', 'entity.other.attribute-name.gx'],
  ['model:Value', 'model', 'storage.modifier.attribute.model.gx'],
  ['@if isDanger {', '@if', 'keyword.control.conditional.gx'],
  ['@if isDanger {', 'isDanger', 'meta.embedded.expression.go'],
  ['@transition:fade=140ms', 'transition', 'keyword.other.directive.transition.gx'],
  ['@transition:fade=140ms', '140ms', 'constant.numeric.duration.gx'],
  ['@transition:fade=140ms', 'Click', 'entity.other.attribute-name.event.gx'],
  ['@transition:fade=140ms', 'u.onVent', 'meta.embedded.expression.go'],
  ['@transition:fade=140ms', 'ref', 'keyword.other.ref.gx'],
  ['} @else if', '@else if', 'keyword.control.conditional.gx'],
  ['raw:Custom', 'raw', 'storage.modifier.attribute.raw.gx'],
  ['} @else {', '@else', 'keyword.control.conditional.gx'],
  ['@for (item of', '@for', 'keyword.control.loop.for.gx'],
  ['@for (item of', 'item', 'variable.other.loop.item.gx'],
  ['@for (item of', 'of', 'keyword.control.loop.of.gx'],
  ['@for (item of', 'track', 'keyword.control.loop.track.gx'],
  ['@for (item of', 'u.items', 'meta.embedded.expression.go'],
  ['<tk.TButton', 'tk', 'entity.name.namespace.gx'],
  ['<tk.TButton', 'TButton', 'entity.name.type.component.gx'],
  ['<tk.TButton', '$event', 'variable.language.implicit.gx'],
  ['<tk.TButton', '$index', 'variable.language.implicit.gx'],
  ['<tk.TButton', '$count', 'variable.language.implicit.gx'],
  ['<tk.TButton', '$first', 'variable.language.implicit.gx'],
  ['<tk.TButton', '$last', 'variable.language.implicit.gx'],
  ['} @empty {', '@empty', 'keyword.control.loop.empty.gx'],
  ['@switch u.mode()', '@switch', 'keyword.control.switch.gx'],
  ['@case "a":', '@case', 'keyword.control.case.gx'],
  ['@case "b" {', '@case', 'keyword.control.case.gx'],
  ['@default:', '@default', 'keyword.control.default.gx'],
  ['@key u.Level', '@key', 'keyword.control.directive.key.gx'],
  ['<ColorRect color', 'ColorRect', 'entity.name.tag.widget.gx'],
  ['<ColorRect color', '["x"]', 'meta.embedded.expression.go'],
  ['<tk.TTabs model:Selected', 'TTabs', 'entity.name.type.component.gx'],
  ['<:Bar let:ctx>', ':', 'punctuation.definition.slot.gx'],
  ['<:Bar let:ctx>', 'Bar', 'entity.name.tag.slot.gx'],
  ['<:Bar let:ctx>', 'let', 'storage.type.let.gx'],
  ['<:Bar let:ctx>', 'ctx', 'variable.parameter.let.gx'],
  ['</:Bar>', 'Bar', 'entity.name.tag.slot.gx'],
  ['</tk.TTabs>', 'TTabs', 'entity.name.type.component.gx'],
  ['<Portal layer', 'Portal', 'entity.name.tag.portal.gx'],
  ['<PortalTemplate[User]', 'PortalTemplate', 'entity.name.tag.portal.gx'],
  ['<PortalTemplate[User]', 'user', 'variable.parameter.let.gx'],
  ['<PortalOutlet portal', 'PortalOutlet', 'entity.name.tag.portal.gx'],
  ['</PortalTemplate>', 'PortalTemplate', 'entity.name.tag.portal.gx'],
  ['<StatCard @Saved', 'StatCard', 'entity.name.type.component.gx'],
  ['<StatCard @Saved', 'u.save', 'meta.embedded.expression.go'],
  ['<slot name="Footer"', 'slot', 'entity.name.tag.portal.gx'],
  ['</VBox>', 'VBox', 'entity.name.tag.widget.gx'],
  ['</Panel>', 'Panel', 'entity.name.tag.widget.gx'],
  ['<HBox />', 'HBox', 'entity.name.tag.widget.gx'],
  // Zone 4 (balanced braces delegate to source.go)
  ['<StatCard @Saved', '}} />', 'meta.interpolation.gx'],
  ['<Label class="heading"', '"%s: %.0f%%"', 'string.quoted.double.go'],
];

function assertFixture(tok, label) {
  let n = 0;
  for (const [needle, sub, scope, nth] of expectations) {
    const scopes = scopesAt(tok, needle, sub, nth ?? 0);
    n++;
    check(
      scopes && scopes.some((s) => s === scope || s.startsWith(scope + '.') || s.startsWith(scope)),
      `[${label}] ${JSON.stringify(sub)} in ${JSON.stringify(needle)} should have scope ${scope}; got ${JSON.stringify(scopes)}`,
    );
  }
  check(tok.depth === 1, `[${label}] fixture ends in root state (depth ${tok.depth})`);
  return n;
}

function findRepoGx() {
  const out = [];
  const skip = new Set(['node_modules', '.git', '.godot', 'editors', 'vendor']);
  const visit = (dir, depth) => {
    if (depth > 8) {
      return;
    }
    let entries = [];
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const e of entries) {
      if (e.isDirectory()) {
        if (!skip.has(e.name)) {
          visit(path.join(dir, e.name), depth + 1);
        }
      } else if (e.name.endsWith('.gx')) {
        out.push(path.join(dir, e.name));
      }
    }
  };
  visit(repoRoot, 0);
  return out.sort();
}

const grammarsToTest = [['stub source.go', path.join(root, 'test', 'testdata', 'go.stub.tmLanguage.json')]];
const realGo = findRealGoGrammar();
if (realGo) {
  grammarsToTest.push([`real source.go (${realGo})`, realGo]);
} else {
  console.log('  (no installed VS Code Go grammar found; set GX_GO_GRAMMAR to also test against it)');
}
const repoGx = findRepoGx();
for (const [label, goPath] of grammarsToTest) {
  const registry = await makeRegistry(goPath);
  const g = await registry.loadGrammar('source.gx');
  if (!check(g, `[${label}] grammar loads`)) {
    continue;
  }
  const n = assertFixture(tokenize(g, fixture), label);
  const showTok = tokenize(
    g,
    'package p\ncomponent (u *P) P(in Open: bool = true, in Alt: bool = false) {\n\t@show u.Open.Get() {\n\t\t<Label text="ok" />\n\t} @else if u.Alt.Get() {\n\t\t<Label text="alt" />\n\t} @else {\n\t\t<Label text="off" />\n\t}\n\t@showcase\n}\n',
  );
  const showKwScopes = scopesAt(showTok, '@show u.Open.Get() {', '@show', 0);
  check(
    showKwScopes && showKwScopes.includes('keyword.control.conditional.gx'),
    `[${label}] @show keyword scope; got ${JSON.stringify(showKwScopes)}`,
  );
  const showExprScopes = scopesAt(showTok, '@show u.Open.Get() {', 'u.Open.Get()', 0);
  check(
    showExprScopes && showExprScopes.includes('meta.embedded.expression.go'),
    `[${label}] @show condition Go expr scope; got ${JSON.stringify(showExprScopes)}`,
  );
  const showElseIfScopes = scopesAt(showTok, '} @else if u.Alt.Get() {', '@else if', 0);
  check(
    showElseIfScopes && showElseIfScopes.includes('keyword.control.conditional.gx'),
    `[${label}] @show @else if scope; got ${JSON.stringify(showElseIfScopes)}`,
  );
  const showcaseScopes = scopesAt(showTok, '@showcase', '@showcase', 0);
  check(
    !showcaseScopes || !showcaseScopes.includes('keyword.control.conditional.gx'),
    `[${label}] @showcase must not match @show keyword; got ${JSON.stringify(showcaseScopes)}`,
  );
  check(showTok.depth === 1, `[${label}] @show snippet ends in root state (depth ${showTok.depth})`);
  let balanced = 0;
  for (const file of repoGx) {
    const tok = tokenize(g, fs.readFileSync(file, 'utf8'));
    if (check(tok.depth === 1, `[${label}] ${path.relative(repoRoot, file)} ends in root state (depth ${tok.depth})`)) {
      balanced++;
    }
    // Every template tag line in real files must be recognized as a tag (no fall-through text).
    for (const row of tok.lines) {
      const d = /^\s*\}?\s*(@(?:if|else|for|empty|switch|case|default|key|let))\b/.exec(row.line);
      if (d) {
        const scopes = scopesAt(tok, row.line, d[1]) ?? [];
        check(
          scopes.some((s) => s.startsWith('keyword.control.')),
          `[${label}] ${path.relative(repoRoot, file)}: directive ${d[1]} not scoped as keyword (${scopes.join(' ')})`,
        );
      }
      const m = /^\s*<([A-Za-z:][\w.:]*)/.exec(row.line);
      if (m && m[1] !== 'style') {
        const scopes = scopesAt(tok, row.line, m[1].replace(/^:/, '')) ?? [];
        check(
          scopes.some((s) => s.startsWith('entity.name.')),
          `[${label}] ${path.relative(repoRoot, file)}: tag <${m[1]}> not scoped as a tag (${scopes.join(' ')})`,
        );
      }
    }
  }
  ok(`[${label}] ${n} fixture scope assertions; ${balanced}/${repoGx.length} repo .gx files balanced`);
}

// ---------------------------------------------------------------------------------------------
section('6. src/paths.ts unit tests');
const esbuild = require('esbuild');
const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'vscode-gx-test-'));
const helperOut = path.join(tmpDir, 'paths.mjs');
await esbuild.build({
  entryPoints: [path.join(root, 'src', 'paths.ts')],
  bundle: true,
  platform: 'node',
  format: 'esm',
  outfile: helperOut,
  logLevel: 'silent',
});
const H = await import(pathToFileURL(helperOut).href);
{
  const p = H.companionPaths('/w/tkit/tabs.gx');
  check(p.kind === 'gx' && p.go === '/w/tkit/tabs.go' && p.generated === '/w/tkit/tabs_gx.go', 'companionPaths(.gx)');
  const q = H.companionPaths('/w/tkit/tabs_gx.go');
  check(q.kind === 'generated' && q.gx === '/w/tkit/tabs.gx', 'companionPaths(_gx.go)');
  const r = H.companionPaths('/w/tkit/tabs.go');
  check(r.kind === 'go' && r.gx === '/w/tkit/tabs.gx', 'companionPaths(.go)');

  const mac = H.godotLibTargets('darwin', 'arm64', '/p/graphics');
  check(
    mac.primary === '/p/graphics/darwin_arm64.dylib' &&
      mac.copies.join(',') === '/p/graphics/darwin_universal.dylib,/p/graphics/darwin_universal.editor.dylib',
    'godotLibTargets(darwin)',
  );
  const lin = H.godotLibTargets('linux', 'amd64', '/p/graphics');
  check(lin.primary === '/p/graphics/linux_amd64.so' && lin.copies[0] === '/p/graphics/linux_amd64.editor.so', 'godotLibTargets(linux)');
  const win = H.godotLibTargets('win32', 'amd64', '/p/graphics');
  check(win.primary.endsWith('windows_amd64.dll') && win.copies[0].endsWith('windows_amd64.editor.dll'), 'godotLibTargets(win32)');

  const argsMac = H.goDebugBuildArgs('/p/graphics/darwin_arm64.dylib', '.', [], 'darwin');
  check(
    JSON.stringify(argsMac) ===
      JSON.stringify([
        'build',
        '-gcflags=all=-N -l',
        '-ldflags=-w=false -compressdwarf=false',
        '-buildmode=c-shared',
        '-o',
        '/p/graphics/darwin_arm64.dylib',
        '.',
      ]),
    'goDebugBuildArgs(darwin) preserves uncompressed Mach-O DWARF via -ldflags=-w=false -compressdwarf=false',
  );
  const argsLin = H.goDebugBuildArgs('/p/graphics/linux_amd64.so', '.', [], 'linux');
  check(
    JSON.stringify(argsLin) ===
      JSON.stringify(['build', '-gcflags=all=-N -l', '-buildmode=c-shared', '-o', '/p/graphics/linux_amd64.so', '.']),
    'goDebugBuildArgs(linux) uses -gcflags=all=-N -l -buildmode=c-shared',
  );
  check(H.defaultGodotDebugger('darwin') === 'gx-lldb-dap', 'defaultGodotDebugger(darwin) -> gx-lldb-dap');
  check(H.defaultGodotDebugger('linux') === 'go', 'defaultGodotDebugger(linux) -> go');

  const basePlist =
    '<plist version="1.0"><dict><key>com.apple.security.cs.allow-jit</key><true/><key>com.apple.security.get-task-allow</key><false/></dict></plist>';
  check(!H.hasGetTaskAllowEntitlement(basePlist), 'hasGetTaskAllowEntitlement rejects <false/>');
  const mergedPlist = H.mergeDebugEntitlementsPlist(basePlist);
  check(H.hasGetTaskAllowEntitlement(mergedPlist), 'mergeDebugEntitlementsPlist upgrades get-task-allow to <true/>');
  check(mergedPlist.includes('com.apple.security.cs.allow-jit'), 'mergeDebugEntitlementsPlist preserves allow-jit');
  check(
    mergedPlist.includes('com.apple.security.cs.disable-library-validation'),
    'mergeDebugEntitlementsPlist adds disable-library-validation',
  );
  const appInfo = H.enclosingMacAppBundle('/Applications/Godot.app/Contents/MacOS/Godot');
  check(
    appInfo && appInfo.appDir === '/Applications/Godot.app' && appInfo.relExec === 'Contents/MacOS/Godot',
    'enclosingMacAppBundle(/Applications/Godot.app/...)',
  );
  check(H.enclosingMacAppBundle('/usr/local/bin/godot') === undefined, 'enclosingMacAppBundle(plain bin)');
  const cands = H.godotCandidates('darwin', { GODOT_BIN: '/x/godot' }, '/home/u');
  check(
    cands[0] === '/x/godot' && cands[1] === 'godot' && cands[2] === 'godot4' && cands.includes('/Applications/Godot.app/Contents/MacOS/godot'),
    'godotCandidates order: GODOT_BIN, godot, godot4, /Applications/Godot.app',
  );

  const a1 = H.parseCommandArgs(['file:///w/tkit/tabs.gx', { component: 'TTabs', testRun: '^TestTabs$' }]);
  check(a1.target === 'file:///w/tkit/tabs.gx' && a1.component === 'TTabs' && a1.testRun === '^TestTabs$', 'parseCommandArgs(CodeLens)');
  const a2 = H.parseCommandArgs([{ scheme: 'file', fsPath: '/w/a.gx', path: '/w/a.gx' }]);
  check(a2.target === '/w/a.gx', 'parseCommandArgs(vscode.Uri)');
  check(H.parseCommandArgs([]).target === undefined, 'parseCommandArgs()');
  check(H.parseCommandArgs([{ uri: 'file:///w/b.gx' }]).target === 'file:///w/b.gx', 'parseCommandArgs({uri})');
  check(H.targetToFsPath('file:///w/my%20dir/a.gx') === path.normalize('/w/my dir/a.gx'), 'targetToFsPath decodes file URIs');
  check(H.packageNameOf('// x\npackage hud\n') === 'hud', 'packageNameOf');

  check(H.tagToAutoClose('\t<VBox gap=8>') === 'VBox', 'autoClose <VBox>');
  check(H.tagToAutoClose('<tk.TTabs model:Selected={u.tab}>') === 'tk.TTabs', 'autoClose <tk.TTabs>');
  check(H.tagToAutoClose('<:Bar let:ctx>') === ':Bar', 'autoClose <:Bar>');
  check(H.tagToAutoClose('<PortalTemplate[User] let:user>') === 'PortalTemplate', 'autoClose <PortalTemplate[User]>');
  check(H.tagToAutoClose('<Label hidden={a > b}>') === 'Label', 'autoClose ignores > inside {}');
  check(H.tagToAutoClose('<Button\n\tlabel="x"\n>') === 'Button', 'autoClose multi-line tag');
  check(H.tagToAutoClose('<Label text="x" />') === undefined, 'no autoClose for self-closing');
  check(H.tagToAutoClose('</VBox>') === undefined, 'no autoClose for closing tag');
  check(H.tagToAutoClose('<style>') === undefined, 'no autoClose for <style> (autoClosingPairs)');
  check(H.tagToAutoClose('<Label text={a >') === undefined, 'no autoClose inside unbalanced {');
  check(H.tagToAutoClose('@if a < b && c >') === undefined, 'no autoClose for comparison operators');

  const sub = H.substituteVariables('${workspaceFolder}/godot/${env:GX_T}', {
    workspaceFolder: '/w',
    env: { GX_T: 'x' },
    home: '/h',
  });
  check(sub === '/w/godot/x', 'substituteVariables');
}
fs.rmSync(tmpDir, { recursive: true, force: true });
ok('paths.ts helpers');

// ---------------------------------------------------------------------------------------------
section('7. TypeScript typecheck & esbuild bundle');
try {
  execFileSync(process.execPath, [require.resolve('typescript/bin/tsc'), '-p', root, '--noEmit'], {
    cwd: root,
    stdio: 'pipe',
  });
  check(true, 'tsc');
  ok('tsc --noEmit: 0 errors');
} catch (err) {
  check(false, `tsc --noEmit failed:\n${err.stdout?.toString() ?? ''}${err.stderr?.toString() ?? ''}`);
}
const bundle = await esbuild.build({
  entryPoints: [path.join(root, 'src', 'extension.ts')],
  bundle: true,
  external: ['vscode'],
  format: 'cjs',
  platform: 'node',
  target: 'node18',
  write: false,
  logLevel: 'silent',
});
check(bundle.errors.length === 0 && bundle.warnings.length === 0, 'esbuild bundle has 0 errors / 0 warnings');
const bundleText = bundle.outputFiles[0].text;
check(/require\("vscode"\)/.test(bundleText), 'bundle keeps vscode external');
check(bundleText.includes('vscode-languageclient') || bundleText.includes('LanguageClient'), 'bundle includes vscode-languageclient');
for (const id of contributed) {
  check(bundleText.includes(`"${id}"`), `bundle registers ${id}`);
}
const dist = path.join(root, 'dist', 'extension.js');
if (check(fs.existsSync(dist), 'dist/extension.js exists (run `npm run compile`)')) {
  const newestSrc = Math.max(
    ...fs.readdirSync(path.join(root, 'src')).map((f) => fs.statSync(path.join(root, 'src', f)).mtimeMs),
  );
  check(fs.statSync(dist).mtimeMs >= newestSrc, 'dist/extension.js is newer than src/ (run `npm run compile`)');
}
ok(`bundle ${(bundleText.length / 1024).toFixed(1)} KiB`);

// ---------------------------------------------------------------------------------------------
section('8. Activation smoke test (dist/extension.js against a mocked vscode API)');
{
  const Module = require('node:module');
  const registeredCmds = new Set();
  const warnings = [];
  const deep = (label) =>
    new Proxy(function () {}, {
      get(_t, prop) {
        if (prop === 'then') return undefined; // never look like a thenable
        if (prop === Symbol.toPrimitive) return () => label;
        if (prop === 'dispose') return () => {};
        return deep(`${label}.${String(prop)}`);
      },
      apply: () => deep(`${label}()`),
      construct: () => deep(`new ${label}`),
    });
  const config = { get: (key, def) => (key === 'lsp.path' ? '/nonexistent/gx-for-smoke-test' : def) };
  // esbuild's __toESM copies own property names, so expose every vscode.* name used by the bundle (both dev & minified).
  const apiNames = new Set([
    'commands', 'workspace', 'window', 'languages', 'tasks', 'debug', 'extensions', 'env',
    'Uri', 'Range', 'Position', 'RelativePattern', 'SnippetString', 'WorkspaceEdit', 'Task',
    'ProcessExecution', 'TaskGroup', 'TaskRevealKind', 'TaskScope', 'ProgressLocation',
    'ViewColumn', 'LanguageStatusSeverity', 'TextDocumentChangeReason',
    'DebugConfigurationProviderTriggerKind', 'DebugAdapterExecutable',
    ...[...fs.readFileSync(dist, 'utf8').matchAll(/\b(?:import_vscode\d*|vscode_\d+|vscode\d*)\.([A-Za-z_][A-Za-z0-9_]*)/g)].map((m) => m[1]),
  ]);
  const vscodeMock = new Proxy(
    {
      commands: {
        registerCommand: (id) => {
          registeredCmds.add(id);
          return { dispose() {} };
        },
        executeCommand: async () => undefined,
      },
      workspace: new Proxy(
        { workspaceFolders: undefined, getConfiguration: () => config },
        { get: (t, p) => (p in t ? t[p] : deep(`workspace.${String(p)}`)) },
      ),
      window: new Proxy(
        {
          showWarningMessage: async (msg) => {
            warnings.push(msg);
            return undefined;
          },
          showErrorMessage: async (msg) => {
            warnings.push(msg);
            return undefined;
          },
          activeTextEditor: undefined,
        },
        { get: (t, p) => (p in t ? t[p] : deep(`window.${String(p)}`)) },
      ),
      languages: { createLanguageStatusItem: () => ({ dispose() {} }) },
    },
    {
      get: (t, p) => (p in t ? t[p] : deep(`vscode.${String(p)}`)),
      ownKeys: (t) => [...new Set([...Reflect.ownKeys(t), ...apiNames])],
      getOwnPropertyDescriptor: (t, p) =>
        Reflect.getOwnPropertyDescriptor(t, p) ?? {
          configurable: true,
          enumerable: true,
          value: deep(`vscode.${String(p)}`),
        },
    },
  );
  const origLoad = Module._load;
  Module._load = function (request, ...rest) {
    return request === 'vscode' ? vscodeMock : origLoad.call(this, request, ...rest);
  };
  try {
    const ext = require(dist);
    check(typeof ext.activate === 'function' && typeof ext.deactivate === 'function', 'exports activate/deactivate');
    const subscriptions = [];
    await ext.activate({ subscriptions, extensionPath: root });
    for (const id of contributed) {
      check(registeredCmds.has(id), `activate() registers ${id}`);
    }
    check(
      warnings.some((w) => w.includes('gx binary not found') && w.includes('github.com/gradii/gx/cmd/gx@latest')),
      'missing gx triggers the go install prompt',
    );
    check(subscriptions.length > 0, 'activate() pushes disposables');
    for (const s of subscriptions) {
      s?.dispose?.();
    }
    await ext.deactivate();
    ok(`activate(): ${registeredCmds.size} commands registered, missing-gx prompt shown`);
  } catch (err) {
    check(false, `activation smoke test threw: ${err.stack ?? err}`);
  } finally {
    Module._load = origLoad;
  }
}

// ---------------------------------------------------------------------------------------------
console.log(`\n${failures === 0 ? 'PASS' : 'FAIL'}: ${passes} checks passed, ${failures} failed`);
process.exit(failures === 0 ? 0 : 1);
