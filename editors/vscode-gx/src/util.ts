// Tool discovery (gx, go, gopls, Godot) and child-process helpers for the gx extension.

import * as cp from 'child_process';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';
import { godotCandidates, substituteVariables } from './paths';

export const isWindows = process.platform === 'win32';

/** Install command offered when `gx` is missing. */
export const GX_INSTALL_PKG = 'github.com/gradii/gx/cmd/gx@latest';

export function expandHome(p: string): string {
  if (p === '~') {
    return os.homedir();
  }
  if (p.startsWith('~/') || p.startsWith('~\\')) {
    return path.join(os.homedir(), p.slice(2));
  }
  return p;
}

/** Expands `~`, `${workspaceFolder}`, `${userHome}`, and `${env:X}` in a user setting path. */
export function expandSettingPath(p: string): string {
  const ws = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
  return expandHome(substituteVariables(p, { workspaceFolder: ws, env: process.env, home: os.homedir() }));
}

export function isExecutableFile(p: string): boolean {
  try {
    const st = fs.statSync(p);
    if (!st.isFile()) {
      return false;
    }
    if (!isWindows) {
      fs.accessSync(p, fs.constants.X_OK);
    }
    return true;
  } catch {
    return false;
  }
}

/** Resolves `name` on PATH (honoring PATHEXT on Windows). Paths containing a separator are checked directly. */
export function lookPath(name: string, envPath: string = process.env.PATH ?? ''): string | undefined {
  if (!name) {
    return undefined;
  }
  const expanded = expandSettingPath(name);
  if (expanded.includes('/') || expanded.includes('\\') || path.isAbsolute(expanded)) {
    if (isExecutableFile(expanded)) {
      return expanded;
    }
    if (isWindows && isExecutableFile(expanded + '.exe')) {
      return expanded + '.exe';
    }
    return undefined;
  }
  const exts = isWindows
    ? ['', ...(process.env.PATHEXT ?? '.EXE;.CMD;.BAT;.COM').split(';').filter(Boolean)]
    : [''];
  for (const dir of envPath.split(path.delimiter)) {
    if (!dir) {
      continue;
    }
    for (const ext of exts) {
      const candidate = path.join(expandHome(dir), name + ext);
      if (isExecutableFile(candidate)) {
        return candidate;
      }
    }
  }
  return undefined;
}

function binName(name: string): string {
  return isWindows && !name.toLowerCase().endsWith('.exe') ? name + '.exe' : name;
}

/** Locates the `go` toolchain binary. */
export function resolveGo(): string | undefined {
  const fromGoExt = vscode.workspace.getConfiguration('go').get<Record<string, string>>('alternateTools')?.go;
  const candidates = [
    fromGoExt,
    'go',
    process.env.GOROOT ? path.join(process.env.GOROOT, 'bin', binName('go')) : undefined,
    '/usr/local/go/bin/go',
    '/opt/homebrew/bin/go',
    '/usr/local/bin/go',
    path.join(os.homedir(), 'go', 'bin', binName('go')),
    isWindows ? 'C:\\Program Files\\Go\\bin\\go.exe' : undefined,
  ];
  for (const c of candidates) {
    if (!c) {
      continue;
    }
    const found = lookPath(c);
    if (found) {
      return found;
    }
  }
  return undefined;
}

const goEnvCache = new Map<string, string>();

/** Returns `go env <key>` (cached per session). */
export async function goEnv(key: string): Promise<string | undefined> {
  if (goEnvCache.has(key)) {
    return goEnvCache.get(key);
  }
  const go = resolveGo();
  if (!go) {
    return undefined;
  }
  try {
    const res = await run(go, ['env', key], { cwd: os.homedir() });
    if (res.code === 0) {
      const v = res.stdout.trim();
      goEnvCache.set(key, v);
      return v;
    }
  } catch {
    // ignore
  }
  return undefined;
}

/** Binary directories populated by `go install`: $GOBIN, then each $(go env GOPATH)/bin, then ~/go/bin. */
export async function goInstallDirs(): Promise<string[]> {
  const dirs: string[] = [];
  const gobin = process.env.GOBIN || (await goEnv('GOBIN'));
  if (gobin) {
    dirs.push(gobin);
  }
  const gopath = process.env.GOPATH || (await goEnv('GOPATH'));
  if (gopath) {
    for (const p of gopath.split(path.delimiter)) {
      if (p) {
        dirs.push(path.join(p, 'bin'));
      }
    }
  }
  dirs.push(path.join(os.homedir(), 'go', 'bin'));
  return [...new Set(dirs)];
}

/**
 * Resolves a Go-installed tool (gx, gopls): explicit path -> PATH -> $GOBIN -> GOPATH/bin -> ~/go/bin
 * -> `<workspaceFolder>/bin/<name>` (for the gx repository itself).
 */
export async function resolveGoTool(setting: string, defaultName: string): Promise<string | undefined> {
  const name = (setting || defaultName).trim();
  const direct = lookPath(name);
  if (direct) {
    return direct;
  }
  if (name.includes('/') || name.includes('\\')) {
    return undefined; // explicit path that does not exist
  }
  for (const dir of await goInstallDirs()) {
    const candidate = path.join(dir, binName(name));
    if (isExecutableFile(candidate)) {
      return candidate;
    }
  }
  for (const folder of vscode.workspace.workspaceFolders ?? []) {
    const candidate = path.join(folder.uri.fsPath, 'bin', binName(name));
    if (isExecutableFile(candidate)) {
      return candidate;
    }
  }
  return undefined;
}

export async function resolveGx(): Promise<string | undefined> {
  return resolveGoTool(vscode.workspace.getConfiguration('gx').get<string>('lsp.path', 'gx'), 'gx');
}

/** Resolves the Godot 4.8 binary: explicit -> GODOT_BIN -> godot -> godot4 -> /Applications/Godot.app. */
export function resolveGodot(explicit?: string): string | undefined {
  const configured = explicit || vscode.workspace.getConfiguration('gx').get<string>('godot.executable', '');
  const candidates = configured ? [configured] : godotCandidates(process.platform, process.env, os.homedir());
  for (const c of candidates) {
    const found = lookPath(c);
    if (found) {
      return found;
    }
  }
  return undefined;
}

export interface RunResult {
  code: number;
  stdout: string;
  stderr: string;
}

export interface RunOptions {
  cwd: string;
  env?: NodeJS.ProcessEnv;
  token?: vscode.CancellationToken;
  /** Streams combined stdout/stderr chunks (e.g. into an OutputChannel). */
  onOutput?: (chunk: string) => void;
}

/** Runs a process to completion without a shell. Rejects only when the process cannot be spawned. */
export function run(cmd: string, args: readonly string[], opts: RunOptions): Promise<RunResult> {
  return new Promise((resolve, reject) => {
    let child: cp.ChildProcess;
    try {
      child = cp.spawn(cmd, args, {
        cwd: opts.cwd,
        env: opts.env ?? process.env,
        shell: false,
        windowsHide: true,
      });
    } catch (err) {
      reject(err);
      return;
    }
    let stdout = '';
    let stderr = '';
    child.stdout?.on('data', (d: Buffer) => {
      const s = d.toString();
      stdout += s;
      opts.onOutput?.(s);
    });
    child.stderr?.on('data', (d: Buffer) => {
      const s = d.toString();
      stderr += s;
      opts.onOutput?.(s);
    });
    const sub = opts.token?.onCancellationRequested(() => child.kill());
    child.on('error', (err) => {
      sub?.dispose();
      reject(err);
    });
    child.on('close', (code, signal) => {
      sub?.dispose();
      resolve({ code: code ?? (signal ? 128 : 1), stdout, stderr });
    });
  });
}

/** Quotes a command line for display in output channels only (never executed through a shell). */
export function displayCommand(cmd: string, args: readonly string[]): string {
  const q = (s: string) => (/^[\w@%+=:,./-]+$/.test(s) ? s : JSON.stringify(s));
  return [cmd, ...args].map(q).join(' ');
}

/** Ensures the Go extension (golang.go, providing `type: "go"` / dlv dap) is installed. */
export async function ensureGoExtension(): Promise<boolean> {
  if (vscode.extensions.getExtension('golang.go')) {
    return true;
  }
  const pick = await vscode.window.showErrorMessage(
    'gx debugging uses the Go extension (golang.go) to drive Delve (dlv dap). Install it now?',
    'Install Go Extension',
    'Cancel',
  );
  if (pick === 'Install Go Extension') {
    await vscode.commands.executeCommand('workbench.extensions.installExtension', 'golang.go');
  }
  return false;
}

export function delay(ms: number, token?: vscode.CancellationToken): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(done, ms);
    const sub = token?.onCancellationRequested(done);
    function done() {
      clearTimeout(t);
      sub?.dispose();
      resolve();
    }
  });
}
