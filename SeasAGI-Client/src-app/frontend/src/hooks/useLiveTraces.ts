import { useCallback, useEffect, useRef, useState } from "react";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import * as cmd from "../utils/commands";
import type { LiveTrace } from "../utils/types";

// Backend event carrying one in-flight request snapshot per state change (app_livetrace.go).
export const LIVE_TRACE_EVENT = "gateway:trace_update";
// A finished trace stays visible this long while the persisted history catches up.
export const FINISHED_LINGER_MS = 15_000;
// Upper bound of traces kept in memory (the backend keeps 50 finished ones).
const MAX_LIVE_ENTRIES = 200;
// Events are coalesced per request and flushed at most this often, so a burst of concurrent
// requests causes one render instead of one per event.
const FLUSH_INTERVAL_MS = 100;

export const isActiveTrace = (trace: LiveTrace) => trace.status === "running" || trace.status === "committed";

// mergeTrace keeps the newest snapshot of each request (seq increases with every backend change,
// so an initial snapshot racing an event can never roll a request back).
function mergeTraces(prev: Record<string, LiveTrace>, batch: LiveTrace[]): Record<string, LiveTrace> {
  let next = prev;
  for (const snap of batch) {
    const existing = next[snap.request_id];
    if (existing && existing.seq >= snap.seq) continue;
    if (next === prev) next = { ...prev };
    next[snap.request_id] = snap;
  }
  if (next === prev) return prev;
  const ids = Object.keys(next);
  if (ids.length > MAX_LIVE_ENTRIES) {
    const finished = ids.filter((id) => !isActiveTrace(next[id])).sort((a, b) => next[a].seq - next[b].seq);
    for (const id of finished.slice(0, ids.length - MAX_LIVE_ENTRIES)) delete next[id];
  }
  return next;
}

interface UseLiveTracesOptions {
  // Called (debounced) after a request finishes, so the persisted history appears without a manual refresh.
  onRequestFinished?: () => void;
}

// useLiveTraces loads the in-flight snapshot and keeps it current through gateway:trace_update.
export function useLiveTraces({ onRequestFinished }: UseLiveTracesOptions = {}) {
  const [traces, setTraces] = useState<Record<string, LiveTrace>>({});
  const [unavailable, setUnavailable] = useState(false);
  const finishedRef = useRef(onRequestFinished);
  finishedRef.current = onRequestFinished;

  useEffect(() => {
    let disposed = false;
    const pending = new Map<string, LiveTrace>();
    let flushTimer: number | undefined;
    let finishTimer: number | undefined;

    const flush = () => {
      flushTimer = undefined;
      if (disposed || pending.size === 0) return;
      const batch = Array.from(pending.values());
      pending.clear();
      setTraces((prev) => mergeTraces(prev, batch));
      if (batch.some((snap) => !isActiveTrace(snap))) {
        window.clearTimeout(finishTimer);
        finishTimer = window.setTimeout(() => {
          if (!disposed) finishedRef.current?.();
        }, 400);
      }
    };
    const enqueue = (snap: LiveTrace | null | undefined) => {
      if (disposed || !snap || !snap.request_id) return;
      const queued = pending.get(snap.request_id);
      if (!queued || queued.seq < snap.seq) pending.set(snap.request_id, snap);
      if (flushTimer === undefined) flushTimer = window.setTimeout(flush, FLUSH_INTERVAL_MS);
    };

    // Subscribe first, then load the snapshot: nothing between the two is lost, and seq dedupes overlaps.
    let off: (() => void) | undefined;
    try {
      off = EventsOn(LIVE_TRACE_EVENT, (snap: LiveTrace) => enqueue(snap));
    } catch {
      setUnavailable(true);
    }
    cmd
      .listActiveRequestTraces()
      .then((list) => list.forEach(enqueue))
      .catch(() => {
        if (!disposed) setUnavailable(true);
      });

    return () => {
      disposed = true;
      window.clearTimeout(flushTimer);
      window.clearTimeout(finishTimer);
      off?.();
    };
  }, []);

  // Drop finished traces once they have lingered long enough (they live on in the persisted history).
  const pruneExpired = useCallback((now: number) => {
    setTraces((prev) => {
      let next = prev;
      for (const [id, trace] of Object.entries(prev)) {
        if (isActiveTrace(trace)) continue;
        const updated = Date.parse(trace.updated_at);
        if (Number.isNaN(updated) || now - updated > FINISHED_LINGER_MS) {
          if (next === prev) next = { ...prev };
          delete next[id];
        }
      }
      return next;
    });
  }, []);

  return { traces, unavailable, pruneExpired };
}
