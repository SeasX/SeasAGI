// SeasAGI cost engine — one shared engine, two shells:
//   1. the Explore Artifact (this directory, hypothetical numbers typed by hand)
//   2. the SeasAGI client cost module (later, real numbers from local logs)
// Formulas live here only. Prices come from prices.snapshot.json, which is
// generated from pricing/model-prices.yaml — never edit prices by hand here.
//
// Cost per finished task, not cost per token:
//   attempts      = 1 / (1 - retryRate)        // failed tasks are retried until done
//   effectiveIn   = inputTokens * (1 - cacheHitRate)
//                 + inputTokens * cacheHitRate * (cacheReadPrice / inputPrice)
//   rawTaskCost   = effectiveIn/1e6 * inputPer1M + outputTokens/1e6 * outputPer1M
//   taskCost      = rawTaskCost * attempts
//   monthlyCost   = taskCost * tasksPerMonth
(function (global) {
  "use strict";

  function taskCost(model, opts) {
    var inputTokens = +opts.inputTokens || 0;
    var outputTokens = +opts.outputTokens || 0;
    var retryRate = clampRate(opts.retryRate);
    var cacheHitRate = clampRate(opts.cacheHitRate);
    var cacheReadPer1M =
      model.cache_read_per_1m != null ? model.cache_read_per_1m : model.input_per_1m * 0.1;
    var effectiveInputCostPer1M =
      model.input_per_1m * (1 - cacheHitRate) + cacheReadPer1M * cacheHitRate;
    var raw =
      (inputTokens / 1e6) * effectiveInputCostPer1M +
      (outputTokens / 1e6) * model.output_per_1m;
    var attempts = 1 / (1 - retryRate);
    return { rawTaskCost: raw, taskCost: raw * attempts, attempts: attempts };
  }

  function monthly(model, opts) {
    var t = taskCost(model, opts);
    var tasks = +opts.tasksPerMonth || 0;
    return {
      taskCost: t.taskCost,
      rawTaskCost: t.rawTaskCost,
      attempts: t.attempts,
      monthlyCost: t.taskCost * tasks,
      tasksPerMonth: tasks,
    };
  }

  // Mix: shareCheap of tasks go to the cheap model, the rest to the flagship.
  function routedMix(flagship, cheap, opts, shareCheap) {
    var share = clampRate(shareCheap);
    var f = monthly(flagship, opts);
    var c = monthly(cheap, opts);
    var mixedMonthly = f.monthlyCost * (1 - share) + c.monthlyCost * share;
    return {
      monthlyCost: mixedMonthly,
      taskCost: f.taskCost * (1 - share) + c.taskCost * share,
      flagshipOnly: f.monthlyCost,
      saving: f.monthlyCost - mixedMonthly,
      savingPct: f.monthlyCost > 0 ? (f.monthlyCost - mixedMonthly) / f.monthlyCost : 0,
      shareCheap: share,
    };
  }

  function clampRate(v) {
    v = +v || 0;
    if (v < 0) return 0;
    if (v > 0.95) return 0.95;
    return v;
  }

  var api = { taskCost: taskCost, monthly: monthly, routedMix: routedMix };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  global.SeasAGICostEngine = api;
})(typeof window !== "undefined" ? window : globalThis);
