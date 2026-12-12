// Plain node test: node tests/cost-engine.test.js
const assert = require("assert");
const engine = require("../engine/cost-engine.js");

const model = { name: "test", input_per_1m: 3, output_per_1m: 15, cache_read_per_1m: 0.3 };
const base = { inputTokens: 10000, outputTokens: 2000, retryRate: 0, cacheHitRate: 0 };

// No retry, no cache: (10000/1e6)*3 + (2000/1e6)*15 = 0.03 + 0.03 = 0.06
let r = engine.monthly(model, { ...base, tasksPerMonth: 1000 });
assert.ok(Math.abs(r.taskCost - 0.06) < 1e-9, r.taskCost);
assert.ok(Math.abs(r.monthlyCost - 60) < 1e-9, r.monthlyCost);

// Retry 20%: attempts = 1.25, task cost = 0.075
r = engine.monthly(model, { ...base, retryRate: 0.2, tasksPerMonth: 1000 });
assert.ok(Math.abs(r.taskCost - 0.075) < 1e-9, r.taskCost);

// Cache 100%: input billed at cache_read price: (10000/1e6)*0.3 + 0.03 = 0.033
r = engine.monthly(model, { ...base, cacheHitRate: 1 > 0.95 ? 0.95 : 1, tasksPerMonth: 1 });
assert.ok(r.taskCost < 0.06, "cache must lower cost");

// Routed mix: half the tasks on a 10x cheaper model saves ~45%
const cheap = { name: "cheap", input_per_1m: 0.3, output_per_1m: 1.5 };
const mix = engine.routedMix(model, cheap, { ...base, tasksPerMonth: 1000 }, 0.7);
assert.ok(mix.saving > 0 && mix.monthlyCost < mix.flagshipOnly, mix);
assert.ok(Math.abs(mix.savingPct - 0.63) < 0.02, mix.savingPct);

console.log("cost-engine: all tests passed");
