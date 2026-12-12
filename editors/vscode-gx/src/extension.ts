// vscode-gx entrypoint: gx lsp client lifecycle, companion navigation, workspace generation,
// and .gx debugging commands (gxtest via dlv dap, Godot 4.8 launch & attach).

import * as fs from 'fs';
import * as path from 'path';
import * as vscode from 'vscode';
import {
  LanguageClient,
  type LanguageClientOptions,
  type Middleware,
  type ServerOptions,
  State,
} from 'vscode-languageclient/node';
import { registerAutoCloseTags } from './autoClose';
import { debugComponentTest, debugGodot48, registerDebugging } from './debug';
import { companionPaths, packageNameOf, parseCommandArgs, targetToFsPath } from './paths';
import { buildGxTask, GX_TASK_TYPE, GxTaskProvider, runTaskAndWait } from './tasks';
import {
  displayCommand,
  expandSettingPath,
  GX_INSTALL_PKG,
  resolveGo,
  resolveGoTool,
  resolveGx,
  run,
} from './util';

let client: LanguageClient | undefined;
let serverOutput: vscode.OutputChannel;
let log: vscode.OutputChannel;
let status: vscode.LanguageStatusItem;
let starting: Promise<void> | undefined;
let missingPromptShown = false;
let watcher: vscode.FileSystemWatcher | undefined;

export async function activate(ctx: vscode.ExtensionContext): Promise<void> {
  serverOutput = vscode.window.createOutputChannel('gx Language Server');
  log = vscode.window.createOutputChannel('gx');
  status = vscode.languages.createLanguageStatusItem('gx.server', { language: 'gx' });
  status.name = 'gx Language Server';
  status.command = { command: 'gx.showOutput', title: 'Show Output' };
  ctx.subscriptions.push(serverOutput, log, status);

  const cmd = (id: string, fn: (...args: unknown[]) => unknown) =>
    ctx.subscriptions.push(vscode.commands.registerCommand(id, fn));

  cmd('gx.restartServer', () => restartServer());
  cmd('gx.installServer', () => installGx());
  cmd('gx.showOutput', () => serverOutput.show(true));
  cmd('gx.openCompanionGo', (...args) => openCompanionGo(args));
  cmd('gx.openGeneratedGo', (...args) => openGeneratedGo(args));
  cmd('gx.generateWorkspace', (...args) => generateWorkspace(args));
  cmd('gx.debugComponentTest', async (...args) => {
    const t = parseCommandArgs(args);
    const file = targetFile(t.target);
    if (!file) {
      void vscode.window.showWarningMessage('gx: open a .gx file to debug its component tests.');
      return false;
    }
    return debugComponentTest(file, t, log);
  });
  cmd('gx.debugGodot48', (...args) => debugGodot48(targetFile(parseCommandArgs(args).target)));

  ctx.subscriptions.push(vscode.tasks.registerTaskProvider(GX_TASK_TYPE, new GxTaskProvider()));
  registerDebugging(ctx, log);
  registerAutoCloseTags(ctx);

  ctx.subscriptions.push(
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration('gx.lsp') || e.affectsConfiguration('gx.trace.server')) {
        void restartServer();
      }
    }),
    { dispose: () => watcher?.dispose() },
  );

  await startServer();
}

export async function deactivate(): Promise<void> {
  const c = client;
  client = undefined;
  if (c) {
    try {
      await c.stop();
    } catch {
      // already stopped
    }
  }
}

// ---------------------------------------------------------------------------------------------
// Language server lifecycle

function setStatus(text: string, severity: vscode.LanguageStatusSeverity, detail?: string, busy = false): void {
  status.text = text;
  status.severity = severity;
  status.detail = detail;
  status.busy = busy;
}

async function startServer(): Promise<void> {
  if (starting) {
    return starting;
  }
  starting = doStartServer().finally(() => {
    starting = undefined;
  });
  return starting;
}

async function doStartServer(): Promise<void> {
  const cfg = vscode.workspace.getConfiguration('gx');
  setStatus('gx: starting', vscode.LanguageStatusSeverity.Information, undefined, true);

  const gxPath = await resolveGx();
  if (!gxPath) {
    setStatus('gx: not installed', vscode.LanguageStatusSeverity.Error, 'gx binary not found');
    status.command = { command: 'gx.installServer', title: 'Install gx' };
    void promptMissingGx();
    return;
  }
  status.command = { command: 'gx.showOutput', title: 'Show Output' };

  const goplsSetting = cfg.get<string>('lsp.goplsPath', 'gopls');
  const gopls = (await resolveGoTool(goplsSetting, 'gopls')) ?? goplsSetting;
  const generateOnSave = cfg.get<boolean>('lsp.generateOnSave', true);
  const logFile = cfg.get<string>('lsp.logFile', '');
  const args = [
    'lsp',
    '--stdio',
    `--gopls=${gopls}`,
    `--generate-on-save=${generateOnSave}`,
    ...(logFile ? [`--log=${expandSettingPath(logFile)}`] : []),
    ...cfg.get<string[]>('lsp.args', []),
  ];
  serverOutput.appendLine(`[client] starting ${displayCommand(gxPath, args)}`);

  const cwd = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
  const exec = { command: gxPath, args, options: { cwd, env: { ...process.env } } };
  const serverOptions: ServerOptions = { run: exec, debug: exec };

  const middleware: Middleware = {
    provideInlayHints: (document, range, token, next) =>
      vscode.workspace.getConfiguration('gx', document).get<boolean>('inlayHints.enabled', true)
        ? next(document, range, token)
        : [],
  };

  watcher?.dispose();
  watcher = vscode.workspace.createFileSystemWatcher('**/*.{gx,go}');
  const clientOptions: LanguageClientOptions = {
    documentSelector: [
      { scheme: 'file', language: 'gx' },
      { scheme: 'untitled', language: 'gx' },
    ],
    synchronize: { fileEvents: watcher, configurationSection: 'gx' },
    initializationOptions: {
      generateOnSave,
      goplsPath: gopls,
      inlayHints: cfg.get<boolean>('inlayHints.enabled', true),
    },
    outputChannel: serverOutput,
    middleware,
  };

  const c = new LanguageClient('gx', 'gx Language Server', serverOptions, clientOptions);
  c.onDidChangeState((e) => {
    if (e.newState === State.Running) {
      setStatus('gx', vscode.LanguageStatusSeverity.Information, `gx lsp · ${gxPath}`);
    } else if (e.newState === State.Stopped && client === c) {
      setStatus('gx: stopped', vscode.LanguageStatusSeverity.Warning, 'Run "gx: Restart Language Server"');
    }
  });
  client = c;
  try {
    await c.start();
  } catch (err) {
    watcher?.dispose();
    watcher = undefined;
    client = undefined;
    setStatus('gx: failed', vscode.LanguageStatusSeverity.Error, String(err));
    serverOutput.appendLine(`[client] failed to start gx lsp: ${String(err)}`);
    const pick = await vscode.window.showErrorMessage(
      `gx lsp failed to start (${gxPath}). An older gx without the "lsp" subcommand may be installed.`,
      'Install/Update gx',
      'Show Output',
    );
    if (pick === 'Install/Update gx') {
      void installGx();
    } else if (pick === 'Show Output') {
      serverOutput.show(true);
    }
  }
}

async function restartServer(): Promise<void> {
  if (starting) {
    await starting;
  }
  const c = client;
  client = undefined;
  if (c) {
    try {
      await c.stop();
    } catch (err) {
      serverOutput.appendLine(`[client] stop: ${String(err)}`);
    }
  }
  missingPromptShown = false;
  await startServer();
}

async function promptMissingGx(): Promise<void> {
  if (missingPromptShown) {
    return;
  }
  missingPromptShown = true;
  const pick = await vscode.window.showWarningMessage(
    'gx binary not found (looked at gx.lsp.path, PATH, $GOBIN, $(go env GOPATH)/bin). Install it with `go install ' +
      GX_INSTALL_PKG +
      '`?',
    'Install',
    'Set gx.lsp.path',
  );
  if (pick === 'Install') {
    await installGx();
  } else if (pick === 'Set gx.lsp.path') {
    void vscode.commands.executeCommand('workbench.action.openSettings', 'gx.lsp.path');
  }
}

async function installGx(): Promise<void> {
  const go = resolveGo();
  if (!go) {
    void vscode.window.showErrorMessage('gx: the Go toolchain is required to install gx (https://go.dev/dl/).');
    return;
  }
  const args = ['install', GX_INSTALL_PKG];
  const ok = await vscode.window.withProgress(
    { location: vscode.ProgressLocation.Notification, title: `gx: ${displayCommand('go', args)}`, cancellable: true },
    async (_p, token) => {
      log.appendLine(`[gx] ${displayCommand(go, args)}`);
      try {
        const res = await run(go, args, {
          cwd: vscode.workspace.workspaceFolders?.[0]?.uri.fsPath ?? process.cwd(),
          env: { ...process.env, CGO_ENABLED: '0' },
          token,
          onOutput: (s) => log.append(s),
        });
        return res.code === 0;
      } catch (err) {
        log.appendLine(String(err));
        return false;
      }
    },
  );
  if (!ok) {
    log.show(true);
    void vscode.window.showErrorMessage('gx: go install failed (see the "gx" output channel).');
    return;
  }
  void vscode.window.showInformationMessage('gx installed. Restarting the gx language server…');
  await restartServer();
}

// ---------------------------------------------------------------------------------------------
// Companion navigation & generation

function targetFile(target: string | undefined): string | undefined {
  if (target) {
    return targetToFsPath(target);
  }
  const doc = vscode.window.activeTextEditor?.document;
  return doc && doc.uri.scheme === 'file' ? doc.uri.fsPath : undefined;
}

async function openFile(file: string, column: vscode.ViewColumn, preview?: boolean): Promise<void> {
  const doc = await vscode.workspace.openTextDocument(vscode.Uri.file(file));
  await vscode.window.showTextDocument(doc, { viewColumn: column, preview });
}

async function openCompanionGo(args: unknown[]): Promise<void> {
  const file = targetFile(parseCommandArgs(args).target);
  if (!file) {
    void vscode.window.showWarningMessage('gx: open a .gx or .go file first.');
    return;
  }
  const c = companionPaths(file);
  if (c.kind === 'go' || c.kind === 'generated') {
    if (fs.existsSync(c.gx)) {
      await openFile(c.gx, vscode.ViewColumn.Active);
    } else {
      void vscode.window.showInformationMessage(`gx: no ${path.basename(c.gx)} next to ${path.basename(file)}.`);
    }
    return;
  }
  if (c.kind !== 'gx') {
    void vscode.window.showWarningMessage('gx: not a .gx/.go file.');
    return;
  }
  if (fs.existsSync(c.go)) {
    await openFile(c.go, vscode.ViewColumn.Active);
    return;
  }
  const pick = await vscode.window.showInformationMessage(
    `gx: ${path.basename(c.go)} does not exist. Create the companion state file?`,
    'Create',
  );
  if (pick !== 'Create') {
    return;
  }
  let src = '';
  try {
    src = fs.readFileSync(c.gx, 'utf8');
  } catch {
    // unreadable .gx: fall back to the directory name
  }
  const pkg = packageNameOf(src) ?? path.basename(path.dirname(c.gx)).replace(/[^A-Za-z0-9_]/g, '_');
  const edit = new vscode.WorkspaceEdit();
  const uri = vscode.Uri.file(c.go);
  edit.createFile(uri, { ignoreIfExists: true });
  edit.insert(uri, new vscode.Position(0, 0), `package ${pkg}\n`);
  await vscode.workspace.applyEdit(edit);
  await openFile(c.go, vscode.ViewColumn.Active);
}

async function openGeneratedGo(args: unknown[]): Promise<void> {
  const file = targetFile(parseCommandArgs(args).target);
  if (!file) {
    void vscode.window.showWarningMessage('gx: open a .gx file first.');
    return;
  }
  const c = companionPaths(file);
  if (!fs.existsSync(c.generated)) {
    const pick = await vscode.window.showInformationMessage(
      `gx: ${path.basename(c.generated)} has not been generated yet.`,
      'Run gx generate',
    );
    if (pick !== 'Run gx generate') {
      return;
    }
    await vscode.workspace.saveAll(false);
    const code = await runGenerate(path.dirname(file), ['.']);
    if (code !== 0 || !fs.existsSync(c.generated)) {
      void vscode.window.showErrorMessage('gx generate failed (see the Problems panel / terminal).');
      return;
    }
  }
  await openFile(c.generated, vscode.ViewColumn.Beside, true);
}

async function runGenerate(cwd: string, args: string[]): Promise<number | undefined> {
  const gx = await resolveGx();
  if (!gx) {
    void promptMissingGx();
    return undefined;
  }
  const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(cwd));
  const task = buildGxTask(
    gx,
    { type: GX_TASK_TYPE, command: 'generate', args },
    folder ?? vscode.TaskScope.Workspace,
    cwd,
  );
  return runTaskAndWait(task);
}

async function generateWorkspace(args: unknown[]): Promise<void> {
  const t = parseCommandArgs(args);
  await vscode.workspace.saveAll(false);
  const dirs: string[] = [];
  if (t.target) {
    const p = targetToFsPath(t.target);
    dirs.push(fs.existsSync(p) && fs.statSync(p).isDirectory() ? p : path.dirname(p));
  } else {
    for (const folder of vscode.workspace.workspaceFolders ?? []) {
      const hasGx = await vscode.workspace.findFiles(
        new vscode.RelativePattern(folder, '**/*.gx'),
        '**/node_modules/**',
        1,
      );
      if (hasGx.length > 0) {
        dirs.push(folder.uri.fsPath);
      }
    }
  }
  if (dirs.length === 0) {
    void vscode.window.showInformationMessage('gx: no .gx files found in the workspace.');
    return;
  }
  let failed = 0;
  for (const dir of dirs) {
    const code = await runGenerate(dir, ['./...']);
    if (code !== 0) {
      failed++;
    }
  }
  if (failed === 0) {
    vscode.window.setStatusBarMessage('$(check) gx generate ./... succeeded', 4000);
  } else {
    void vscode.window.showErrorMessage(`gx generate failed in ${failed} folder(s); see the Problems panel.`);
  }
}
