import assert from 'node:assert/strict';
import { test } from 'node:test';
import { reasoningLine, toolCallShape, toolResultText } from '../src/toolDisplay';

test('a shell command shows once, as a command, and a Codex command and patch show as what they are', () => {
  assert.deepEqual(toolCallShape({ tool_name: 'Bash', input: { command: 'go test ./...', description: 'Run the tests' } }),
    { name: 'Bash', head: '', body: 'command', command: 'go test ./...', patch: '' });
  assert.deepEqual(toolCallShape({ tool_name: 'shell', provider_tool_name: 'exec_command', input: { cmd: 'make', workdir: '/tmp' } }),
    { name: 'exec_command', head: '', body: 'command', command: 'make', patch: '' });
  assert.equal(toolCallShape({ tool_name: 'shell', input: { command: ['bash', '-lc', 'go vet ./...'] } }).command, 'go vet ./...');
  assert.equal(toolCallShape({ tool_name: 'shell', input: { command: ['ls', '-la'] } }).command, 'ls -la');
  const patch = '*** Begin Patch\n*** Update File: internal/webhook/handler.go\n@@\n-old\n+new\n*** End Patch';
  assert.deepEqual(toolCallShape({ tool_name: 'edit_file', provider_tool_name: 'apply_patch', input: { input: patch } }),
    { name: 'apply_patch', head: 'internal/webhook/handler.go', body: 'patch', command: '', patch });
});

test('the input is offered only when it says more than the head', () => {
  assert.equal(toolCallShape({ tool_name: 'Read', input: { file_path: '/repo/a/b/c/d.go' } }).body, 'none');
  assert.equal(toolCallShape({ tool_name: 'Read', input: { file_path: '/repo/a/b/c/d.go' } }).head, '…/b/c/d.go');
  assert.equal(toolCallShape({ tool_name: 'Read', input: { file_path: 'd.go', offset: 10 } }).body, 'input');
  assert.equal(toolCallShape({ tool_name: 'Grep', input: { pattern: 'TODO' } }).body, 'none');
  assert.equal(toolCallShape({ tool_name: 'Bash', input: { command: {}, pattern: 'fallback' } }).head, 'fallback', 'a command that is no string keeps its fallback head');
  assert.equal(toolCallShape({ tool_name: '', input: {} }).name, 'tool');
});

test('a result of text blocks reads as their text; anything else as JSON', () => {
  assert.equal(toolResultText([{ type: 'text', text: 'one' }, { type: 'text', text: 'two' }]), 'one\ntwo');
  assert.equal(toolResultText([]), '[]');
  assert.equal(toolResultText([1, 2]), '[\n  1,\n  2\n]');
  assert.equal(toolResultText([{ type: 'image', text: 'x' }]), '[\n  {\n    "type": "image",\n    "text": "x"\n  }\n]');
  assert.equal(toolResultText(null), '');
  assert.equal(toolResultText('plain'), 'plain');
});

test('a reasoning summary line has no Markdown marks and an ellipsis only when cut', () => {
  assert.deepEqual(reasoningLine('**Planning the change**'), { line: 'Planning the change', cut: false });
  assert.deepEqual(reasoningLine('**Planning**\n\nMore detail.'), { line: 'Planning', cut: true });
  assert.equal(reasoningLine('x'.repeat(100)).cut, true);
});
