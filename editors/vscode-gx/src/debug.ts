// .gx source-level debugging:
//  - gx.debugComponentTest: vscode-go `dlv dap` test session for the .gx package (gxtest).
//  - gx-godot DebugConfigurationProvider / gx.debugGodot48: gx generate -> c-shared debug build
//    (-gcflags=all=-N -l) -> spawn Godot 4.8 -> attach dlv dap (local PID) -> kill Godot on session end.

import * as cp from 'child_process';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';
import {
  companionPaths,
  defaultGodotDebugger,
  godotLibTargets,
  goDebugBuildArgs,
  substituteVariables,
} from './paths';
import { ensureMacDebuggableGodot, resolveLldbDap } from './macosDebug';
import {
  delay,
  displayCommand,
  ensureGoExtension,
  goEnv,
  resolveGo,
  resolveGodot,
  resolveGx,
  run,
} from './util';

export const GODOT_DEBUG_TYPE = 'gx-godot';
export const LLDB_DAP_DEBUG_TYPE = 'gx-lldb-dap';
const PID_KEY = '__gxGodotPid';

export interface GxGodotLaunchConfig extends vscode.DebugConfiguration {
  projectDir?: string;
  graphicsDir?: string;
  package?: string;
  godotPath?: string;
  godotArgs?: string[];
  generate?: boolean;
  buildFlags?: string[];
  env?: Record<string, string>;
  attachDelayMs?: number;
  debugger?: 'auto' | 'gx-lldb-dap' | 'go' | 'lldb-dap' | 'lldb';
}

/** Spawned Godot processes, keyed by PID. */
const godotChildren = new Map<number, cp.ChildProcess>();
/** PIDs whose attach session has not been observed yet. */
const pendingAttach = new Map<number, NodeJS.Timeout>();

let godotOutput: vscode.OutputChannel | undefined;
function godotChannel(): vscode.OutputChannel {
  if (!godotOutput) {
    godotOutput = vscode.window.createOutputChannel('gx: Godot 4.8');
  }
  return godotOutput;
}

/** Finds Godot project roots (directories containing `graphics/project.godot`). */
export async function findGodotProjects(folder?: vscode.WorkspaceFolder): Promise<string[]> {
  const include = folder ? new vscode.RelativePattern(folder, '**/graphics/project.godot') : '**/graphics/project.godot';
  const files = await vscode.workspace.findFiles(include, '**/{node_modules,.godot,.git}/**', 50);
  return [...new Set(files.map((f) => path.dirname(path.dirname(f.fsPath))))].sort();
}

/** Walks up from `start` to the nearest directory containing `graphics/project.godot`. */
export function findEnclosingGodotProject(start: string): string | undefined {
  let dir = start;
  for (let i = 0; i < 32; i++) {
    if (fs.existsSync(path.join(dir, 'graphics', 'project.godot'))) {
      return dir;
    }
    const parent = path.dirname(dir);
    if (parent === dir) {
      break;
    }
    dir = parent;
  }
  return undefined;
}

/** Picks the Godot project for a debug session (enclosing active file, single match, or quick pick). */
export async function pickGodotProject(
  folder: vscode.WorkspaceFolder | undefined,
  hintFile?: string,
): Promise<string | undefined> {
  const active = hintFile ?? vscode.window.activeTextEditor?.document.uri.fsPath;
  if (active) {
    const enclosing = findEnclosingGodotProject(path.dirname(active));
    if (enclosing) {
      return enclosing;
    }
  }
  const projects = await findGodotProjects(folder);
  if (projects.length === 1) {
    return projects[0];
  }
  if (projects.length === 0) {
    void vscode.window.showErrorMessage(
      'gx: no Godot project found (expected a Go `package main` directory containing graphics/project.godot).',
    );
    return undefined;
  }
  const pick = await vscode.window.showQuickPick(
    projects.map((p) => ({ label: path.basename(p), description: vscode.workspace.asRelativePath(p), fsPath: p })),
    { placeHolder: 'Select the Godot 4.8 project to launch & debug' },
  );
  return pick?.fsPath;
}

export class GxGodotDebugConfigurationProvider implements vscode.DebugConfigurationProvider {
  constructor(private readonly log: vscode.OutputChannel) {}

  async provideDebugConfigurations(folder: vscode.WorkspaceFolder | undefined): Promise<vscode.DebugConfiguration[]> {
    const projects = await findGodotProjects(folder);
    const base = folder?.uri.fsPath;
    const toVar = (p: string) => {
      if (!base) {
        return p;
      }
      const rel = path.relative(base, p);
      return rel ? '${workspaceFolder}/' + rel.split(path.sep).join('/') : '${workspaceFolder}';
    };
    const dirs = projects.length > 0 ? projects : [base ?? '${workspaceFolder}'];
    return dirs.map((p) => ({
      type: GODOT_DEBUG_TYPE,
      request: 'launch',
      name: dirs.length > 1 ? `gx: Launch & Attach Godot 4.8 (${path.basename(p)})` : 'gx: Launch & Attach Godot 4.8',
      projectDir: toVar(p),
      generate: true,
    }));
  }

  /**
   * Builds the GDExtension, spawns Godot, and returns a `type: "go"` (or lldb) attach configuration.
   * Done in this (pre-substitution) phase because VS Code re-resolves configurations whose type changes.
   */
  async resolveDebugConfiguration(
    folder: vscode.WorkspaceFolder | undefined,
    config: GxGodotLaunchConfig,
    token?: vscode.CancellationToken,
  ): Promise<vscode.DebugConfiguration | undefined | null> {
    if (!config.type && !config.request && !config.name) {
      // F5 without launch.json.
      config = { type: GODOT_DEBUG_TYPE, request: 'launch', name: 'gx: Launch & Attach Godot 4.8', generate: true };
    }
    if (config.type !== GODOT_DEBUG_TYPE) {
      return config;
    }
    folder = folder ?? vscode.workspace.workspaceFolders?.[0];
    const vars = {
      workspaceFolder: folder?.uri.fsPath,
      file: vscode.window.activeTextEditor?.document.uri.fsPath,
      env: process.env,
      home: os.homedir(),
    };
    const sub = (v: string | undefined) => (v === undefined ? undefined : substituteVariables(v, vars));

    let projectDir = sub(config.projectDir);
    if (!projectDir) {
      projectDir = await pickGodotProject(folder);
      if (!projectDir) {
        return undefined;
      }
    }
    projectDir = path.resolve(folder?.uri.fsPath ?? process.cwd(), projectDir);
    const graphicsDir = path.resolve(projectDir, sub(config.graphicsDir) ?? 'graphics');
    if (!fs.existsSync(path.join(graphicsDir, 'project.godot'))) {
      void vscode.window.showErrorMessage(`gx: ${graphicsDir} does not contain project.godot.`);
      return undefined;
    }
    try {
      return await launchGodotAndAttach(
        {
          ...config,
          projectDir,
          graphicsDir,
          godotPath: sub(config.godotPath),
          godotArgs: (config.godotArgs ?? []).map((a) => substituteVariables(a, vars)),
          buildFlags: (config.buildFlags ?? []).map((a) => substituteVariables(a, vars)),
          package: sub(config.package) ?? '.',
        },
        this.log,
        token,
      );
    } catch (err) {
      this.log.appendLine(`[gx-godot] ${String(err)}`);
      void vscode.window.showErrorMessage(`gx: Godot debug launch failed: ${String(err)}`);
      return undefined;
    }
  }
}

async function launchGodotAndAttach(
  config: GxGodotLaunchConfig & { projectDir: string; graphicsDir: string },
  log: vscode.OutputChannel,
  outerToken?: vscode.CancellationToken,
): Promise<vscode.DebugConfiguration | undefined> {
  const rawKind = config.debugger ?? 'auto';
  const kind = rawKind === 'auto' ? defaultGodotDebugger(process.platform) : rawKind;
  if (kind === 'go' && !(await ensureGoExtension())) {
    return undefined;
  }
  if (kind === 'gx-lldb-dap') {
    const lldbDap = await resolveLldbDap();
    if (!lldbDap) {
      void vscode.window.showErrorMessage(
        'gx: lldb-dap not found (install Xcode Command Line Tools via `xcode-select --install` or set gx.godot.lldbDapPath).',
      );
      return undefined;
    }
  }
  const godot = resolveGodot(config.godotPath);
  if (!godot) {
    const pick = await vscode.window.showErrorMessage(
      'gx: Godot 4.8 binary not found (set gx.godot.executable or GODOT_BIN, or add godot/godot4 to PATH).',
      'Open Settings',
    );
    if (pick) {
      void vscode.commands.executeCommand('workbench.action.openSettings', 'gx.godot.executable');
    }
    return undefined;
  }
  const go = resolveGo();
  if (!go) {
    void vscode.window.showErrorMessage('gx: Go toolchain not found on PATH.');
    return undefined;
  }
  const env: NodeJS.ProcessEnv = { ...process.env, ...(config.env ?? {}) };
  const cfg = vscode.workspace.getConfiguration('gx');
  const attachDelay = config.attachDelayMs ?? cfg.get<number>('godot.attachDelayMs', 1500);

  return vscode.window.withProgress(
    { location: vscode.ProgressLocation.Notification, title: 'gx: Godot 4.8 debug', cancellable: true },
    async (progress, token) => {
      const cancelled = () => token.isCancellationRequested || !!outerToken?.isCancellationRequested;
      const out = (s: string) => log.append(s);
      const step = async (title: string, cmd: string, args: string[], extraEnv?: NodeJS.ProcessEnv) => {
        progress.report({ message: title });
        log.appendLine(`[gx-godot] (cd ${config.projectDir} && ${displayCommand(cmd, args)})`);
        const res = await run(cmd, args, {
          cwd: config.projectDir,
          env: { ...env, ...(extraEnv ?? {}) },
          token,
          onOutput: out,
        });
        if (res.code !== 0) {
          log.show(true);
          throw new Error(`${title} failed (exit ${res.code}); see the "gx" output channel`);
        }
      };

      // 1. gx generate
      if (config.generate !== false) {
        const gx = await resolveGx();
        if (!gx) {
          throw new Error('gx binary not found (run "gx: Install/Update gx")');
        }
        await vscode.workspace.saveAll(false);
        await step('gx generate ./...', gx, ['generate', './...']);
      }
      if (cancelled()) {
        return undefined;
      }

      // 2. c-shared debug build + platform target sync
      const goarch = (await goEnv('GOARCH')) || process.arch.replace('x64', 'amd64');
      const libs = godotLibTargets(process.platform, goarch, config.graphicsDir);
      fs.rmSync(libs.primary, { force: true });
      await step(
        `go build -buildmode=c-shared (${path.basename(libs.primary)})`,
        go,
        goDebugBuildArgs(libs.primary, config.package ?? '.', config.buildFlags ?? [], process.platform),
        { CGO_ENABLED: '1' },
      );
      for (const copy of libs.copies) {
        fs.rmSync(copy, { force: true });
        fs.copyFileSync(libs.primary, copy);
        log.appendLine(`[gx-godot] synced ${path.basename(libs.primary)} -> ${path.basename(copy)}`);
      }
      if (cancelled()) {
        return undefined;
      }

      // 3. Ensure macOS Godot binary has get-task-allow (cached APFS CoW debug bundle)
      progress.report({ message: 'verifying Godot debug entitlements' });
      const debugGodot = await ensureMacDebuggableGodot(godot, log, token);
      if (cancelled()) {
        return undefined;
      }

      const args = ['--path', config.graphicsDir, ...cfg.get<string[]>('godot.args', []), ...(config.godotArgs ?? [])];
      if (kind === 'gx-lldb-dap') {
        const cleanEnv: Record<string, string> = {};
        for (const [k, v] of Object.entries(env)) {
          if (typeof v === 'string') {
            cleanEnv[k] = v;
          }
        }
        const editorLib = libs.copies.find((p) => p.endsWith('.editor.dylib')) ?? libs.primary;
        return {
          type: LLDB_DAP_DEBUG_TYPE,
          request: 'launch',
          name: `${config.name || 'gx: Godot 4.8'} (lldb-dap)`,
          program: debugGodot,
          args,
          cwd: config.graphicsDir,
          env: cleanEnv,
          initCommands: [
            'settings set target.inline-breakpoint-strategy always',
            `target modules add ${JSON.stringify(editorLib)}`,
          ],
          preRunCommands: ['process handle SIGURG --notify false --pass true --stop false'],
        };
      }

      // 4. spawn Godot (GUI, only for this user-initiated debug session) and attach
      progress.report({ message: 'starting Godot 4.8' });
      const chan = godotChannel();
      chan.appendLine(`[gx-godot] ${displayCommand(debugGodot, args)}`);
      chan.show(true);
      const child = cp.spawn(debugGodot, args, { cwd: config.graphicsDir, env, windowsHide: false });
      const spawnError = new Promise<Error>((resolve) => child.once('error', resolve));
      child.stdout?.on('data', (d: Buffer) => chan.append(d.toString()));
      child.stderr?.on('data', (d: Buffer) => chan.append(d.toString()));
      const pid = child.pid;
      if (pid === undefined) {
        throw await spawnError;
      }
      godotChildren.set(pid, child);
      child.on('exit', (code, signal) => {
        chan.appendLine(`[gx-godot] Godot (pid ${pid}) exited (${signal ?? code})`);
        godotChildren.delete(pid);
        clearPending(pid);
        const session = findSessionForPid(pid);
        if (session) {
          void vscode.debug.stopDebugging(session);
        }
      });

      await delay(attachDelay, token);
      if (cancelled()) {
        killGodot(pid);
        return undefined;
      }
      if (child.exitCode !== null || child.signalCode !== null) {
        throw new Error(`Godot exited before the debugger could attach (see "gx: Godot 4.8" output)`);
      }

      // Kill Godot if no debug session picks it up (e.g. the attach failed to start).
      pendingAttach.set(
        pid,
        setTimeout(() => {
          if (pendingAttach.has(pid)) {
            pendingAttach.delete(pid);
            log.appendLine(`[gx-godot] no debug session attached to pid ${pid}; terminating Godot`);
            killGodot(pid);
          }
        }, 60_000),
      );

      const name = `${config.name || 'gx: Godot 4.8'} (pid ${pid})`;
      switch (kind) {
        case 'lldb-dap':
          return { type: 'lldb-dap', request: 'attach', name, pid, [PID_KEY]: pid };
        case 'lldb':
          return { type: 'lldb', request: 'attach', name, pid, [PID_KEY]: pid };
        default:
          return {
            type: 'go',
            request: 'attach',
            mode: 'local',
            name,
            processId: pid,
            cwd: config.projectDir,
            dlvFlags: ['--check-go-version=false'],
            [PID_KEY]: pid,
          };
      }
    },
  );
}

function clearPending(pid: number): void {
  const t = pendingAttach.get(pid);
  if (t) {
    clearTimeout(t);
    pendingAttach.delete(pid);
  }
}

const sessionsByPid = new Map<number, vscode.DebugSession>();

function findSessionForPid(pid: number): vscode.DebugSession | undefined {
  return sessionsByPid.get(pid);
}

function godotPidOf(session: vscode.DebugSession): number | undefined {
  const pid = session.configuration?.[PID_KEY];
  return typeof pid === 'number' ? pid : undefined;
}

/** Terminates a spawned Godot child: SIGTERM, then SIGKILL after 3s. */
export function killGodot(pid: number): void {
  const child = godotChildren.get(pid);
  if (!child || child.exitCode !== null || child.signalCode !== null) {
    godotChildren.delete(pid);
    return;
  }
  child.kill(process.platform === 'win32' ? undefined : 'SIGTERM');
  setTimeout(() => {
    if (child.exitCode === null && child.signalCode === null) {
      child.kill('SIGKILL');
    }
  }, 3000).unref?.();
}

/** Kills every spawned Godot process (extension deactivation). */
export function disposeGodotChildren(): void {
  for (const pid of [...godotChildren.keys()]) {
    clearPending(pid);
    killGodot(pid);
  }
}

/** Reports whether Go files in `dir` import `graphics.gd/` (requiring the Godot host rather than pure-Go gxtest). */
function dirImportsGraphicsGd(dir: string): boolean {
  try {
    for (const entry of fs.readdirSync(dir)) {
      if (!entry.endsWith('.go') || entry.endsWith('_gx.go')) {
        continue;
      }
      const src = fs.readFileSync(path.join(dir, entry), 'utf8');
      if (src.includes('"graphics.gd/')) {
        return true;
      }
    }
  } catch {
    // ignore unreadable directory
  }
  return false;
}

/** Starts a vscode-go `dlv dap` test session for the package containing the given .gx/.go file. */
export async function debugComponentTest(
  file: string,
  opts: { testRun?: string; component?: string },
  log: vscode.OutputChannel,
): Promise<boolean> {
  const dir = path.dirname(file);
  if (dirImportsGraphicsGd(dir) && findEnclosingGodotProject(dir)) {
    return debugGodot48(file);
  }
  if (!(await ensureGoExtension())) {
    return false;
  }
  const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(file));

  // Keep *_gx.go (and its //line DWARF mapping) in sync with the .gx buffers being debugged.
  await vscode.workspace.saveAll(false);
  const gx = await resolveGx();
  if (gx && companionPaths(file).kind !== 'other') {
    log.appendLine(`[gx] (cd ${dir} && ${displayCommand(gx, ['generate', '.'])})`);
    const res = await run(gx, ['generate', '.'], { cwd: dir, onOutput: (s) => log.append(s) });
    if (res.code !== 0) {
      log.show(true);
      void vscode.window.showErrorMessage('gx generate failed; fix the .gx errors before debugging (see "gx" output).');
      return false;
    }
  }

  const cfg = vscode.workspace.getConfiguration('gx');
  // vscode-go models `go test` debugging as request "launch" + mode "test" (Delve `dlv dap` test mode);
  // .gx breakpoints resolve through the //line directives emitted into *_gx.go.
  const debugConfig: vscode.DebugConfiguration = {
    type: 'go',
    request: 'launch',
    mode: 'test',
    name: `gx: Debug Component Tests (${path.basename(dir)}${opts.component ? ` · ${opts.component}` : ''})`,
    program: dir,
    cwd: dir,
    buildFlags: cfg.get<string>('debug.testBuildFlags', '-tags=sigdebug'),
    dlvFlags: ['--check-go-version=false'],
    args: opts.testRun ? ['-test.run', opts.testRun, '-test.v'] : ['-test.v'],
  };
  return vscode.debug.startDebugging(folder, debugConfig);
}

/** Registers the gx-godot provider plus session bookkeeping that kills Godot when debugging ends. */
export function registerDebugging(ctx: vscode.ExtensionContext, log: vscode.OutputChannel): void {
  const provider = new GxGodotDebugConfigurationProvider(log);
  const lldbFactory: vscode.DebugAdapterDescriptorFactory = {
    async createDebugAdapterDescriptor(): Promise<vscode.DebugAdapterDescriptor | undefined> {
      const bin = await resolveLldbDap();
      if (!bin) {
        throw new Error('lldb-dap executable not found (install Xcode Command Line Tools or set gx.godot.lldbDapPath).');
      }
      log.appendLine(`[gx-lldb-dap] starting ${bin}`);
      return new vscode.DebugAdapterExecutable(bin, []);
    },
  };
  ctx.subscriptions.push(
    vscode.debug.registerDebugConfigurationProvider(GODOT_DEBUG_TYPE, provider),
    vscode.debug.registerDebugAdapterDescriptorFactory(LLDB_DAP_DEBUG_TYPE, lldbFactory),
    // Dynamic entries (Run and Debug dropdown) only provide; resolution stays with `provider`.
    vscode.debug.registerDebugConfigurationProvider(
      GODOT_DEBUG_TYPE,
      { provideDebugConfigurations: (folder) => provider.provideDebugConfigurations(folder) },
      vscode.DebugConfigurationProviderTriggerKind.Dynamic,
    ),
    vscode.debug.onDidStartDebugSession((session) => {
      const pid = godotPidOf(session);
      if (pid !== undefined) {
        clearPending(pid);
        sessionsByPid.set(pid, session);
      }
    }),
    vscode.debug.onDidTerminateDebugSession((session) => {
      const pid = godotPidOf(session);
      if (pid !== undefined) {
        sessionsByPid.delete(pid);
        clearPending(pid);
        killGodot(pid);
      }
    }),
    { dispose: disposeGodotChildren },
  );
}

/** Command handler for gx.debugGodot48. */
export async function debugGodot48(hintFile?: string): Promise<boolean> {
  const hintUri = hintFile ? vscode.Uri.file(hintFile) : vscode.window.activeTextEditor?.document.uri;
  const folder = (hintUri && vscode.workspace.getWorkspaceFolder(hintUri)) ?? vscode.workspace.workspaceFolders?.[0];
  const projectDir = await pickGodotProject(folder, hintFile);
  if (!projectDir) {
    return false;
  }
  return vscode.debug.startDebugging(folder, {
    type: GODOT_DEBUG_TYPE,
    request: 'launch',
    name: `gx: Launch & Attach Godot 4.8 (${path.basename(projectDir)})`,
    projectDir,
    generate: true,
  });
}
