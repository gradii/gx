// Pure helpers shared by the extension host code and the Node test suite.
// This module MUST NOT import "vscode" so test/validate_grammar.mjs can bundle
// and unit-test it outside VS Code.

import * as path from 'path';

/** Companion file set for a `.gx` component file. */
export interface CompanionPaths {
  /** `<dir>/<stem>.gx` */
  gx: string;
  /** `<dir>/<stem>.go` (hand-written companion state & methods) */
  go: string;
  /** `<dir>/<stem>_gx.go` (AOT output of `gx generate`) */
  generated: string;
  /** Kind of the input path. */
  kind: 'gx' | 'go' | 'generated' | 'other';
}

/** Computes the `.gx` / `.go` / `_gx.go` triple for any member of the set. */
export function companionPaths(file: string): CompanionPaths {
  const dir = path.dirname(file);
  const base = path.basename(file);
  let stem: string;
  let kind: CompanionPaths['kind'];
  if (base.endsWith('_gx.go')) {
    stem = base.slice(0, -'_gx.go'.length);
    kind = 'generated';
  } else if (base.endsWith('.gx')) {
    stem = base.slice(0, -'.gx'.length);
    kind = 'gx';
  } else if (base.endsWith('.go')) {
    stem = base.slice(0, -'.go'.length);
    kind = 'go';
  } else {
    const ext = path.extname(base);
    stem = ext ? base.slice(0, -ext.length) : base;
    kind = 'other';
  }
  return {
    gx: path.join(dir, stem + '.gx'),
    go: path.join(dir, stem + '.go'),
    generated: path.join(dir, stem + '_gx.go'),
    kind,
  };
}

/** The c-shared GDExtension library targets referenced by `graphics/go.gdextension`. */
export interface GodotLibTargets {
  /** Library written by `go build -buildmode=c-shared -o <primary>`. */
  primary: string;
  /** Copies synced from `primary` (universal / editor variants). */
  copies: string[];
}

/**
 * Mirrors examples/scripts/gd-test.sh: darwin_<arch>.dylib (+ darwin_universal.dylib +
 * darwin_universal.editor.dylib), linux_<arch>.so (+ .editor.so), windows_<arch>.dll (+ .editor.dll).
 */
export function godotLibTargets(platform: string, goarch: string, graphicsDir: string): GodotLibTargets {
  const j = (name: string) => path.join(graphicsDir, name);
  switch (platform) {
    case 'darwin':
      return {
        primary: j(`darwin_${goarch}.dylib`),
        copies: [j('darwin_universal.dylib'), j('darwin_universal.editor.dylib')],
      };
    case 'linux':
      return { primary: j(`linux_${goarch}.so`), copies: [j(`linux_${goarch}.editor.so`)] };
    case 'win32':
      return { primary: j(`windows_${goarch}.dll`), copies: [j(`windows_${goarch}.editor.dll`)] };
    default:
      throw new Error(`unsupported host platform for Godot GDExtension builds: ${platform}`);
  }
}

/**
 * `go build` arguments for a debuggable c-shared GDExtension library (`-gcflags=all=-N -l`).
 * On macOS (`darwin`), Go's linker strips/compresses `__DWARF` in `-buildmode=c-shared` unless
 * `-ldflags=-w=false -compressdwarf=false` is explicitly passed.
 */
export function goDebugBuildArgs(
  output: string,
  pkg: string,
  extra: readonly string[] = [],
  platform: string = process.platform,
): string[] {
  const hasLdflags = extra.some((f) => f === '-ldflags' || f.startsWith('-ldflags='));
  const darwinDwarf = platform === 'darwin' && !hasLdflags ? ['-ldflags=-w=false -compressdwarf=false'] : [];
  return ['build', '-gcflags=all=-N -l', ...darwinDwarf, '-buildmode=c-shared', ...extra, '-o', output, pkg || '.'];
}

/** Picks the default Godot GDExtension debugger for the host OS (`gx-lldb-dap` on macOS, `go` elsewhere). */
export function defaultGodotDebugger(platform: string = process.platform): 'gx-lldb-dap' | 'go' {
  return platform === 'darwin' ? 'gx-lldb-dap' : 'go';
}

/** Reports whether an Apple entitlements plist XML string grants `com.apple.security.get-task-allow`. */
export function hasGetTaskAllowEntitlement(xml: string): boolean {
  return /<key>\s*com\.apple\.security\.get-task-allow\s*<\/key>\s*<true\s*\/>/i.test(xml);
}

/**
 * Merges existing Apple entitlements plist XML (if any) with `com.apple.security.get-task-allow`
 * and `com.apple.security.cs.disable-library-validation` set to `<true/>` so `lldb-dap`/`dlv` can
 * attach/debug and `dlopen` unsigned Go `c-shared` GDExtension dylibs.
 */
export function mergeDebugEntitlementsPlist(existingXml?: string): string {
  const required = [
    'com.apple.security.get-task-allow',
    'com.apple.security.cs.disable-library-validation',
  ];
  const dictMatch = existingXml ? /<dict>([\s\S]*?)<\/dict>/i.exec(existingXml) : null;
  let body = dictMatch ? dictMatch[1] : '';
  for (const key of required) {
    const escaped = key.replace(/\./g, '\\.');
    const keyRe = new RegExp(`(<key>\\s*${escaped}\\s*<\\/key>\\s*)<(?:true|false)\\s*\\/>`, 'i');
    if (keyRe.test(body)) {
      body = body.replace(keyRe, '$1<true/>');
    } else {
      body += `\n\t<key>${key}</key>\n\t<true/>`;
    }
  }
  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">',
    '<plist version="1.0">',
    `<dict>${body}`,
    '</dict>',
    '</plist>',
    '',
  ].join('\n');
}

/** If `executablePath` lives inside a macOS `.app` bundle (`.../Foo.app/Contents/MacOS/Bin`), returns bundle metadata. */
export function enclosingMacAppBundle(executablePath: string): { appDir: string; relExec: string } | undefined {
  const norm = executablePath.replace(/\\/g, '/');
  const m = /^(.+\.app)\/(Contents\/MacOS\/[^/]+)$/.exec(norm);
  if (!m) {
    return undefined;
  }
  return { appDir: m[1], relExec: m[2] };
}

/** Godot binary candidates in auto-detection order (after an explicit setting). */
export function godotCandidates(platform: string, env: NodeJS.ProcessEnv, home: string): string[] {
  const out: string[] = [];
  if (env.GODOT_BIN) {
    out.push(env.GODOT_BIN);
  }
  out.push('godot', 'godot4');
  if (platform === 'darwin') {
    out.push(
      '/Applications/Godot.app/Contents/MacOS/godot',
      '/Applications/Godot.app/Contents/MacOS/Godot',
      path.join(home, 'Applications/Godot.app/Contents/MacOS/Godot'),
    );
  }
  return out;
}

/** Arguments accepted by gx commands (from CodeLens, menus, or the command palette). */
export interface CommandTarget {
  /** File path or URI string, if any. */
  target?: string;
  component?: string;
  testRun?: string;
}

/**
 * Normalizes command arguments. CodeLenses from `gx lsp` pass
 * `[uriString, {component?, testRun?}]`; menus pass a `vscode.Uri`; palette passes nothing.
 */
export function parseCommandArgs(args: readonly unknown[]): CommandTarget {
  const out: CommandTarget = {};
  const visit = (a: unknown): void => {
    if (a === undefined || a === null) {
      return;
    }
    if (typeof a === 'string') {
      if (!out.target) {
        out.target = a;
      }
      return;
    }
    if (Array.isArray(a)) {
      a.forEach(visit);
      return;
    }
    if (typeof a === 'object') {
      const o = a as Record<string, unknown>;
      // vscode.Uri (has scheme + fsPath/path) or {uri: ...} / {file: ...}
      if (typeof o.scheme === 'string' && (typeof o.fsPath === 'string' || typeof o.path === 'string')) {
        if (!out.target) {
          out.target = o.scheme === 'file' && typeof o.fsPath === 'string' ? o.fsPath : String(o.toString?.() ?? o.path);
        }
        return;
      }
      for (const key of ['uri', 'file', 'path', 'textDocument']) {
        if (key in o) {
          visit(o[key]);
        }
      }
      if (typeof o.component === 'string') {
        out.component = o.component;
      }
      if (typeof o.testRun === 'string') {
        out.testRun = o.testRun;
      }
    }
  };
  args.forEach(visit);
  return out;
}

/** Converts a `file://` URI string or plain path to a filesystem path. */
export function targetToFsPath(target: string): string {
  if (/^file:\/\//i.test(target)) {
    const url = new URL(target);
    let p = decodeURIComponent(url.pathname);
    if (/^\/[A-Za-z]:\//.test(p)) {
      p = p.slice(1); // file:///C:/x -> C:/x
    }
    return path.normalize(p);
  }
  return target;
}

/** Extracts the `package <name>` clause from `.gx` source. */
export function packageNameOf(src: string): string | undefined {
  const m = /^\s*package\s+([A-Za-z_][A-Za-z0-9_]*)/m.exec(src);
  return m ? m[1] : undefined;
}

/**
 * Finds the tag name to auto-close given the text that ends right after a typed `>`.
 * Returns undefined for self-closing tags, closing tags, `<style>`, or `>` inside Go expressions.
 */
export function tagToAutoClose(textBefore: string): string | undefined {
  if (!textBefore.endsWith('>') || textBefore.endsWith('/>')) {
    return undefined;
  }
  let searchFrom = textBefore.length - 1;
  for (let attempt = 0; attempt < 32 && searchFrom >= 0; attempt++) {
    const lt = textBefore.lastIndexOf('<', searchFrom);
    if (lt < 0) {
      return undefined;
    }
    searchFrom = lt - 1;
    const candidate = textBefore.slice(lt);
    const m = /^<(:?[A-Za-z_][\w.]*)(\[[^\]]*\])?(?=[\s>])([\s\S]*)>$/.exec(candidate);
    if (!m) {
      continue;
    }
    if (!attrsBalanced(m[3])) {
      continue;
    }
    if (m[1] === 'style') {
      return undefined; // handled by language-configuration autoClosingPairs
    }
    return m[1];
  }
  return undefined;
}

function attrsBalanced(attrs: string): boolean {
  let depth = 0;
  let quote: string | undefined;
  for (let i = 0; i < attrs.length; i++) {
    const c = attrs[i];
    if (quote) {
      if (c === '\\' && quote !== '`') {
        i++;
      } else if (c === quote) {
        quote = undefined;
      }
      continue;
    }
    if (c === '"' || c === '`' || (c === "'" && depth > 0)) {
      quote = c;
    } else if (c === '{') {
      depth++;
    } else if (c === '}') {
      depth--;
      if (depth < 0) {
        return false;
      }
    } else if (depth === 0 && (c === '<' || c === '>')) {
      return false;
    }
  }
  return depth === 0 && quote === undefined;
}

/**
 * Substitutes the common launch.json variables in a string. Unknown variables are left as is.
 */
export function substituteVariables(
  value: string,
  vars: { workspaceFolder?: string; file?: string; env: NodeJS.ProcessEnv; home: string },
): string {
  return value.replace(/\$\{([^}]+)\}/g, (whole, name: string) => {
    if (name === 'workspaceFolder' || name === 'workspaceRoot') {
      return vars.workspaceFolder ?? whole;
    }
    if (name === 'workspaceFolderBasename') {
      return vars.workspaceFolder ? path.basename(vars.workspaceFolder) : whole;
    }
    if (name === 'file') {
      return vars.file ?? whole;
    }
    if (name === 'fileDirname') {
      return vars.file ? path.dirname(vars.file) : whole;
    }
    if (name === 'userHome') {
      return vars.home;
    }
    if (name.startsWith('env:')) {
      return vars.env[name.slice(4)] ?? '';
    }
    return whole;
  });
}
