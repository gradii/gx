// macOS Godot 4.8 GDExtension debug helpers:
//  - Resolves built-in Xcode/LLVM `lldb-dap` (`xcrun -f lldb-dap`) for Mach-O `c-shared` `.dylib` debugging.
//  - Automatically clones (APFS CoW `cp -cR`) and ad-hoc re-signs a cached `Godot-Debug.app` with
//    `com.apple.security.get-task-allow` when `/Applications/Godot.app` uses Hardened Runtime without it.

import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';
import {
  enclosingMacAppBundle,
  hasGetTaskAllowEntitlement,
  mergeDebugEntitlementsPlist,
} from './paths';
import { displayCommand, isExecutableFile, lookPath, run } from './util';

interface CachedGodotMeta {
  sourceExec: string;
  size: number;
  mtimeMs: number;
  debugExec: string;
}

/** Resolves `lldb-dap` (`gx.godot.lldbDapPath` -> `PATH` -> `xcrun -f lldb-dap` -> standard Xcode/CLT paths). */
export async function resolveLldbDap(explicit?: string): Promise<string | undefined> {
  const configured = (explicit ?? vscode.workspace.getConfiguration('gx').get<string>('godot.lldbDapPath', '')).trim();
  if (configured) {
    return lookPath(configured);
  }
  const onPath = lookPath('lldb-dap');
  if (onPath) {
    return onPath;
  }
  if (process.platform === 'darwin') {
    try {
      const xc = await run('/usr/bin/xcrun', ['-f', 'lldb-dap'], { cwd: os.homedir() });
      const candidate = xc.stdout.trim();
      if (xc.code === 0 && candidate && isExecutableFile(candidate)) {
        return candidate;
      }
    } catch {
      // fall through to well-known Xcode / Command Line Tools paths
    }
    for (const p of [
      '/Applications/Xcode.app/Contents/Developer/usr/bin/lldb-dap',
      '/Library/Developer/CommandLineTools/usr/bin/lldb-dap',
      '/opt/homebrew/opt/llvm/bin/lldb-dap',
      '/usr/local/opt/llvm/bin/lldb-dap',
    ]) {
      if (isExecutableFile(p)) {
        return p;
      }
    }
  }
  return undefined;
}

async function readCodesignEntitlements(target: string, token?: vscode.CancellationToken): Promise<string> {
  try {
    const res = await run('/usr/bin/codesign', ['-d', '--entitlements', '-', '--xml', target], {
      cwd: os.homedir(),
      token,
    });
    return (res.stdout || '') + '\n' + (res.stderr || '');
  } catch {
    return '';
  }
}

/**
 * Ensures the Godot executable on macOS carries `com.apple.security.get-task-allow`.
 * Never modifies `/Applications/Godot.app` in place; instead caches an APFS CoW clone under
 * `~/Library/Caches/gx/godot-debug/Godot-Debug.app` and refreshes it only when the source binary changes.
 */
export async function ensureMacDebuggableGodot(
  godotExec: string,
  log: vscode.OutputChannel,
  token?: vscode.CancellationToken,
): Promise<string> {
  if (process.platform !== 'darwin') {
    return godotExec;
  }
  const bundle = enclosingMacAppBundle(godotExec);
  const signSource = bundle ? bundle.appDir : godotExec;
  const existingXml = await readCodesignEntitlements(signSource, token);
  if (hasGetTaskAllowEntitlement(existingXml)) {
    return godotExec;
  }

  const st = fs.statSync(godotExec);
  const cacheRoot = path.join(os.homedir(), 'Library', 'Caches', 'gx', 'godot-debug');
  const metaPath = path.join(cacheRoot, 'meta.json');
  try {
    if (fs.existsSync(metaPath)) {
      const meta = JSON.parse(fs.readFileSync(metaPath, 'utf8')) as CachedGodotMeta;
      if (
        meta.sourceExec === godotExec &&
        meta.size === st.size &&
        Math.abs(meta.mtimeMs - st.mtimeMs) < 1 &&
        isExecutableFile(meta.debugExec)
      ) {
        const cachedXml = await readCodesignEntitlements(
          enclosingMacAppBundle(meta.debugExec)?.appDir ?? meta.debugExec,
          token,
        );
        if (hasGetTaskAllowEntitlement(cachedXml)) {
          log.appendLine(`[gx-godot] using cached debug-signed Godot: ${meta.debugExec}`);
          return meta.debugExec;
        }
      }
    }
  } catch {
    // rebuild cache on corrupt metadata
  }

  fs.mkdirSync(cacheRoot, { recursive: true });
  const dstTarget = bundle ? path.join(cacheRoot, 'Godot-Debug.app') : path.join(cacheRoot, 'godot-debug');
  const debugExec = bundle ? path.join(dstTarget, bundle.relExec) : dstTarget;
  fs.rmSync(dstTarget, { recursive: true, force: true });

  if (bundle) {
    log.appendLine(`[gx-godot] cloning ${bundle.appDir} -> ${dstTarget} (APFS CoW)`);
    let cpRes = await run('/bin/cp', ['-cR', bundle.appDir, dstTarget], { cwd: cacheRoot, token });
    if (cpRes.code !== 0) {
      fs.rmSync(dstTarget, { recursive: true, force: true });
      cpRes = await run('/bin/cp', ['-R', bundle.appDir, dstTarget], { cwd: cacheRoot, token });
    }
    if (cpRes.code !== 0) {
      throw new Error(`failed to clone ${bundle.appDir} for debug signing: ${cpRes.stderr.trim()}`);
    }
  } else {
    fs.copyFileSync(godotExec, dstTarget);
    fs.chmodSync(dstTarget, 0o755);
  }

  const plistPath = path.join(cacheRoot, 'entitlements.plist');
  fs.writeFileSync(plistPath, mergeDebugEntitlementsPlist(existingXml), 'utf8');
  const signArgs = ['--force', '--deep', '-s', '-', '--entitlements', plistPath, dstTarget];
  log.appendLine(`[gx-godot] ${displayCommand('/usr/bin/codesign', signArgs)}`);
  const signRes = await run('/usr/bin/codesign', signArgs, { cwd: cacheRoot, token });
  if (signRes.code !== 0) {
    throw new Error(`codesign failed for ${dstTarget}: ${signRes.stderr.trim()}`);
  }

  const meta: CachedGodotMeta = {
    sourceExec: godotExec,
    size: st.size,
    mtimeMs: st.mtimeMs,
    debugExec,
  };
  fs.writeFileSync(metaPath, JSON.stringify(meta, null, 2), 'utf8');
  log.appendLine(`[gx-godot] ready debug-signed Godot: ${debugExec}`);
  return debugExec;
}
