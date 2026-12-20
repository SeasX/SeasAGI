import { describe, expect, it } from "vitest";
import { parseComboSteps, serializeComboSteps } from "./comboSteps";
import type { ModelComboStep } from "./types";

describe("comboSteps cloud round trip", () => {
  it("preserves advanced step fields through serialize/parse", () => {
    const steps: ModelComboStep[] = [
      {
        channel_id: "ch-1",
        model: "gpt-4o",
        step_role: "primary",
        providers: [{ channel_id: "ch-2", model: "gpt-4o", priority: 2 }],
        channels: ["ch-1", "ch-3"],
        selection_policy: "free_first",
        allow_provider_fallback: true,
        allow_cross_provider_fallback: true,
      },
      { channel_id: "", model: "claude-sonnet-5", step_role: "backup", selection_policy: "cost" },
    ];
    const restored = parseComboSteps(JSON.parse(serializeComboSteps(steps)));
    expect(restored[0].providers).toHaveLength(1);
    expect(restored[0].providers?.[0].channel_id).toBe("ch-2");
    expect(restored[0].channels).toEqual(["ch-1", "ch-3"]);
    expect(restored[0].selection_policy).toBe("free_first");
    expect(restored[0].allow_provider_fallback).toBe(true);
    expect(restored[0].allow_cross_provider_fallback).toBe(true);
    expect(restored[0].step_role).toBe("primary");
    expect(restored[1].model).toBe("claude-sonnet-5");
    expect(restored[1].selection_policy).toBe("cost");
  });

  it("tolerates legacy two-field steps and junk input", () => {
    const restored = parseComboSteps([{ channel_id: "a", model: "m" }]);
    expect(restored).toHaveLength(1);
    expect(restored[0].model).toBe("m");
    expect(parseComboSteps(undefined)).toEqual([]);
    expect(parseComboSteps("nope")).toEqual([]);
  });
});
