import { useCallback, useEffect, useRef, useState } from "react";
import { fetchFreeChannels, trackFunnelEvent } from "../utils/commands";
import { normalizeFreeChannels, type FreeChannel } from "../utils/freeChannels";
import { useAppStore } from "../stores/appStore";
import { useMarketStore } from "../stores/marketStore";

const FREE_CHANNEL_TTL_MS = 5 * 60 * 1000;

export interface UseFreeChannelsOptions {
  // Fetch on mount and whenever the sign-in state flips.
  autoLoad?: boolean;
  // Report the free_channel_view funnel event exactly once per session. Only the Token Market page opts in,
  // so simply visiting Home does not inflate the funnel.
  trackView?: boolean;
}

export interface FreeChannelsState {
  freeChannels: FreeChannel[];
  freeLoading: boolean;
  freeError: string | null;
  freeGuest: boolean;
  // What the server session looked like for the current snapshot (drives "sign in to use" empty states).
  freeLoggedIn: boolean;
  reload: (force?: boolean) => Promise<void>;
}

// useFreeChannels reads and refreshes the shared free-channel session kept in marketStore.
// Token Market, Playground and Home all see the same snapshot; the TTL stops each page from re-fetching.
export function useFreeChannels(options: UseFreeChannelsOptions = {}): FreeChannelsState {
  const { autoLoad = true, trackView = false } = options;
  const isLoggedIn = useAppStore((s) => s.auth.is_logged_in);
  const session = useMarketStore((s) => s.freeChannelSession);
  const setSession = useMarketStore((s) => s.setFreeChannelSession);
  const [freeLoading, setFreeLoading] = useState(false);
  const [freeError, setFreeError] = useState<string | null>(null);
  // Only the latest request may write state; a sign-in flip can otherwise let a stale guest response win.
  const requestSeq = useRef(0);

  const markView = useCallback(() => {
    if (!trackView) return;
    if (useMarketStore.getState().freeChannelSession.viewTracked) return;
    setSession({ viewTracked: true });
    void trackFunnelEvent("free_channel_view", 0, "token_market");
  }, [setSession, trackView]);

  const reload = useCallback(
    async (force = false) => {
      const reqId = ++requestSeq.current;
      setFreeLoading(true);
      setFreeError(null);
      const current = useMarketStore.getState().freeChannelSession;
      const fresh = !!current.fetchedAt && Date.now() - current.fetchedAt < FREE_CHANNEL_TTL_MS;
      // Guests must never reuse a signed-in snapshot: it may contain usable base_urls obtained earlier.
      const cacheUsable = isLoggedIn && !current.guest && !!current.items?.length && fresh;
      if (!force && cacheUsable) {
        setFreeLoading(false);
        markView();
        return;
      }
      try {
        const result = await fetchFreeChannels();
        if (reqId !== requestSeq.current) return;
        if (result.error) {
          setFreeError(result.error);
          setSession({ items: [], fetchedAt: Date.now(), guest: !result.logged_in });
          return;
        }
        const normalized = normalizeFreeChannels(result.channels);
        setSession({ items: normalized, fetchedAt: Date.now(), guest: !result.logged_in });
        if (normalized.length > 0) markView();
      } catch (e) {
        if (reqId !== requestSeq.current) return;
        setFreeError(e instanceof Error ? e.message : String(e));
        setSession({ items: [], fetchedAt: Date.now(), guest: !isLoggedIn });
      } finally {
        if (reqId === requestSeq.current) setFreeLoading(false);
      }
    },
    [isLoggedIn, markView, setSession],
  );

  useEffect(() => {
    if (autoLoad) void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoLoad, isLoggedIn]);

  return {
    freeChannels: session.items ?? [],
    freeLoading,
    freeError,
    freeGuest: session.guest && !isLoggedIn,
    freeLoggedIn: session.fetchedAt !== null ? !session.guest : isLoggedIn,
    reload,
  };
}
