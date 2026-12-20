import test from 'node:test';
import assert from 'node:assert/strict';
import {drops, forecast as estimate, savings} from './static/metrics.js';
const forecast = histories => estimate(histories.map(history => ({history,rate:6.95})));

test('alerts use three earlier snapshots, include the threshold and ignore gaps', () => {
    const previous = [90,100,1000].map(bytes => ({bytes, files:20}));
    assert.deepEqual(drops([{bytes:80,files:0}, ...previous], 0),
        [{field:'bytes',percent:20},{field:'files',percent:100}]);
    assert.deepEqual(drops([{bytes:81,files:null}, ...previous], 0), []);
    assert.deepEqual(drops(previous, 0), []);
});

test('deduplication excludes compression and does not invent missing savings', () => {
    assert.equal(savings({logical:200, unique:100, raw:10}), .5);
    assert.equal(savings({logical:50, unique:100}), 0);
    assert.equal(savings({raw:4}), null);
});

test('forecast uses decimal TB and only extrapolates after a week', () => {
    const latest = {time:'2026-12-19T12:00:00', raw:1e12};
    assert.deepEqual(forecast([[latest]]), {trending:0,cost:[6.95,6.95,6.95]});
    const growing = forecast([[latest, {time:'2026-12-09T12:00:00',raw:9e11}]]);
    assert.equal(growing.trending,1);
    assert.ok(Math.abs(growing.cost[0] - 7.9925) < 1e-9);
    const declining = forecast([[latest, {time:'2026-12-09T12:00:00',raw:2e12}]]);
    assert.equal(declining.cost[1],0);
});

test('a shrinking repository cannot offset storage in other repositories', () => {
    const latest = {time:'2026-12-19T12:00:00', raw:1e12};
    const shrinking = [latest, {time:'2026-12-09T12:00:00', raw:2e12}];
    const {cost, trending} = forecast([shrinking, [latest]]);
    assert.equal(trending, 1);
    assert.deepEqual(cost.slice(1), [6.95, 6.95]);
});

test('rates are per repository', () => {
    const history = [{time:'2026-01-01T00:00:00', raw:1e12}];
    assert.deepEqual(estimate([{history,rate:4},{history,rate:9}]).cost,[13,13,13]);
});
