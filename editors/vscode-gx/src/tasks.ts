// `gx` task type (gx generate / gx check / gx fmt) wired to the $gx problem matcher.

import * as vscode from 'vscode';
import { resolveGx } from './util';

export const GX_TASK_TYPE = 'gx';

interface GxTaskDefinition extends vscode.TaskDefinition {
  command: 'generate' | 'check' | 'fmt';
  args?: string[];
  cwd?: string;
}

const DEFAULT_ARGS: Record<GxTaskDefinition['command'], string[]> = {
  generate: ['./...'],
  check: ['-tests', './...'],
  fmt: ['-w', './...'],
};

export function buildGxTask(
  gxPath: string,
  def: GxTaskDefinition,
  scope: vscode.WorkspaceFolder | vscode.TaskScope,
  cwd?: string,
): vscode.Task {
  const args = [def.command, ...(def.args ?? DEFAULT_ARGS[def.command])];
  const folderPath = typeof scope === 'object' ? scope.uri.fsPath : undefined;
  const task = new vscode.Task(
    def,
    scope,
    def.command,
    'gx',
    new vscode.ProcessExecution(gxPath, args, { cwd: def.cwd ?? cwd ?? folderPath }),
    ['$gx'],
  );
  task.group = def.command === 'generate' ? vscode.TaskGroup.Build : undefined;
  task.presentationOptions = { reveal: vscode.TaskRevealKind.Silent, clear: true };
  return task;
}

export class GxTaskProvider implements vscode.TaskProvider {
  async provideTasks(): Promise<vscode.Task[]> {
    const gx = await resolveGx();
    if (!gx) {
      return [];
    }
    const tasks: vscode.Task[] = [];
    for (const folder of vscode.workspace.workspaceFolders ?? []) {
      for (const command of ['generate', 'check', 'fmt'] as const) {
        tasks.push(buildGxTask(gx, { type: GX_TASK_TYPE, command }, folder));
      }
    }
    return tasks;
  }

  async resolveTask(task: vscode.Task): Promise<vscode.Task | undefined> {
    const def = task.definition as GxTaskDefinition;
    if (!def.command) {
      return undefined;
    }
    const gx = await resolveGx();
    if (!gx) {
      return undefined;
    }
    const scope = task.scope ?? vscode.TaskScope.Workspace;
    return buildGxTask(gx, def, scope);
  }
}

/** Runs a task and resolves with its process exit code (undefined if it never started a process). */
export function runTaskAndWait(task: vscode.Task): Promise<number | undefined> {
  return new Promise((resolve, reject) => {
    let execution: vscode.TaskExecution | undefined;
    const sub = vscode.tasks.onDidEndTaskProcess((e) => {
      if (execution && e.execution === execution) {
        sub.dispose();
        endSub.dispose();
        resolve(e.exitCode);
      }
    });
    const endSub = vscode.tasks.onDidEndTask((e) => {
      // Fallback when the process end event was missed (e.g. task terminated before start).
      if (execution && e.execution === execution) {
        setTimeout(() => {
          sub.dispose();
          endSub.dispose();
          resolve(undefined);
        }, 50);
      }
    });
    vscode.tasks.executeTask(task).then(
      (exec) => {
        execution = exec;
      },
      (err) => {
        sub.dispose();
        endSub.dispose();
        reject(err);
      },
    );
  });
}
