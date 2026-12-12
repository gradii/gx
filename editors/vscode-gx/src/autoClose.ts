// Auto-inserts `</Tag>` after typing the `>` of an opening tag in .gx templates.

import * as vscode from 'vscode';
import { tagToAutoClose } from './paths';

const LOOKBEHIND_LINES = 40;

export function registerAutoCloseTags(ctx: vscode.ExtensionContext): void {
  ctx.subscriptions.push(
    vscode.workspace.onDidChangeTextDocument((e) => {
      if (e.document.languageId !== 'gx' || e.contentChanges.length !== 1) {
        return;
      }
      if (e.reason === vscode.TextDocumentChangeReason.Undo || e.reason === vscode.TextDocumentChangeReason.Redo) {
        return;
      }
      const change = e.contentChanges[0];
      if (change.text !== '>' || !change.range.isEmpty) {
        return;
      }
      if (!vscode.workspace.getConfiguration('gx', e.document).get<boolean>('autoCloseTags', true)) {
        return;
      }
      const editor = vscode.window.activeTextEditor;
      if (!editor || editor.document !== e.document || editor.selections.length !== 1) {
        return;
      }
      const doc = e.document;
      const pos = change.range.start.translate(0, 1);
      const lineText = doc.lineAt(pos.line).text;
      const beforeOnLine = lineText.slice(0, pos.character);
      if (/^\s*\/\//.test(beforeOnLine)) {
        return; // inside a line comment
      }
      const start = new vscode.Position(Math.max(0, pos.line - LOOKBEHIND_LINES), 0);
      const tag = tagToAutoClose(doc.getText(new vscode.Range(start, pos)));
      if (!tag) {
        return;
      }
      const after = lineText.slice(pos.character);
      if (after.trimStart().startsWith(`</${tag}`)) {
        return;
      }
      void editor.insertSnippet(new vscode.SnippetString(`$0</${tag}>`), pos, {
        undoStopBefore: false,
        undoStopAfter: false,
      });
    }),
  );
}
