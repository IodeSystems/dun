/// <reference types="jest" />
// A legacy session (the engine's fixture, internal/harness/testdata/
// legacy-session) as the web client gets it on resume: the history event
// cmd/dun's TestHistoryEvent_LegacySession writes to fixtures/legacy-history.json.
import { bodyFor } from '../src/components/tools/registry';
import { AgentBody } from '../src/components/tools/AgentBody';
import { DiffBody, GenericBody } from '../src/components/tools/bodies';
import { apply, empty } from '../src/lib/events';
import type { Run } from '../src/lib/toolcalls';

import legacy from './fixtures/legacy-history.json';

test('a legacy session renders: its calls in runs with their bodies, ask_user as a question', () => {
  const v = apply(empty, { type: 'history', ...legacy });
  const calls = v.items.filter((i): i is Run => i.kind === 'tools').flatMap((r) => r.calls);
  expect(calls.map((c) => `${c.tool}:${c.state}`)).toEqual([
    'plan_add:done',
    'plan_add:done',
    'agent:done',
    'file_edit:done',
    'eval:done',
    'memory:done',
    'plan_update:done',
  ]);
  const body = (tool: string) => bodyFor(calls.find((c) => c.tool === tool)!);
  expect(body('file_edit')).toBe(DiffBody);
  expect(body('agent')).toBe(AgentBody);
  expect(body('memory')).toBe(GenericBody);
  expect(v.items.some((i) => i.kind === 'question' && i.text === 'Keep the old API?')).toBe(true);
});
