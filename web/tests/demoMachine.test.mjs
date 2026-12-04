import test from 'node:test';
import assert from 'node:assert/strict';
import { initialDemo, demoReducer, activeStep } from '../src/feature/landing/demoMachine.ts';
const act = (s, type) => demoReducer(s, { type });
const ticks = (s, count) => { for (let i=0;i<count;i++) s=act(s,'tick'); return s; };

test('a crash preserves committed results and retries only the interrupted activity', () => {
 let s=ticks(act(initialDemo(),'play'), 6);
 assert.equal(s.journal.length,1);
 assert.equal(activeStep(s),1);
 s=act(s,'crash'); assert.equal(s.alive,false); assert.equal(s.lease,3);
 assert.deepEqual(act(s,'replace'),s); // cannot take over while the lease is valid
 for(let i=0;i<3;i++) s=act(s,'lease');
 s=act(s,'replace'); assert.equal(s.worker,1); assert.equal(s.recovered,1);
 s=ticks(s,5);
 assert.equal(s.journal.length,2); assert.equal(s.attempts[0],1); assert.equal(s.attempts[1],2);
 assert.deepEqual(s.journal.map(e=>e.step),[0,1]);
});

test('approval and durable time require explicit user actions before shipping', () => {
 let s=ticks(act(initialDemo(),'play'),11);
 assert.equal(s.statuses[2],'waiting');
 assert.deepEqual(ticks(s,100),s);
 s=act(s,'approve');s=ticks(s,1);
 assert.equal(s.statuses[3],'waiting');assert.equal(s.attempts[4],0);
 assert.deepEqual(ticks(s,100),s);
 s=act(s,'advance');s=ticks(s,5);
 assert.equal(s.journal.length,5);assert.equal(s.playing,false);assert.equal(activeStep(s),-1);
 assert.deepEqual(act(s,'approve'),s);assert.deepEqual(act(s,'advance'),s);
});

test('pause freezes progress and rejects signal and timer actions',()=>{
 let s=ticks(act(initialDemo(),'play'),11);s=act(s,'play');
 assert.deepEqual(ticks(s,20),s);assert.deepEqual(act(s,'approve'),s);
 s=act(s,'play');s=act(s,'approve');s=ticks(s,1);s=act(s,'play');
 assert.deepEqual(act(s,'advance'),s);
});

test('crashing before the first save produces no invented checkpoint',()=>{
 let s=ticks(act(initialDemo(),'play'),1);s=act(s,'crash');
 for(let i=0;i<3;i++)s=act(s,'lease');
 s=act(s,'replace');s=ticks(s,5);
 assert.equal(s.journal.length,1);assert.equal(s.recovered,0);assert.equal(s.attempts[0],2);
});

test('reset clears recovery state and guards ignore out-of-order actions',()=>{
 let s=initialDemo();for(const action of ['crash','replace','approve','advance','lease','tick'])assert.deepEqual(act(s,action),s);
 s=ticks(act(s,'play'),1);s=act(s,'crash');assert.deepEqual(act(s,'reset'),initialDemo());
});
