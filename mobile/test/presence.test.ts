/// <reference types="jest" />
import { PING, presence } from '../src/lib/presence';

function rig(fail = false) {
  let clock = 0;
  const sent: number[] = [];
  const ping = presence(
    () => {
      sent.push(clock);
      return fail ? Promise.reject(new Error('down')) : Promise.resolve();
    },
    () => clock,
  );
  return { ping, sent, at: (t: number) => (clock = t) };
}

test('the first sign of an idle session sends presence', () => {
  const r = rig();
  r.ping(true);
  expect(r.sent).toEqual([0]);
});

test('at most one every PING', () => {
  const r = rig();
  r.ping(true);
  r.at(PING - 1);
  r.ping(true);
  r.at(PING);
  r.ping(true);
  expect(r.sent).toEqual([0, PING]);
});

test('none while a turn runs or a question waits', () => {
  const r = rig();
  r.ping(false);
  expect(r.sent).toEqual([]);
  r.ping(true);
  expect(r.sent).toEqual([0]);
});

test('a failed send is not counted: the next sign tries again', async () => {
  const r = rig(true);
  r.ping(true);
  await Promise.resolve();
  await Promise.resolve();
  r.at(1);
  r.ping(true);
  expect(r.sent).toEqual([0, 1]);
});
