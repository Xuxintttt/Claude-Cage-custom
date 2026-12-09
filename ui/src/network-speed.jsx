import React, { createContext, useContext, useEffect, useState } from "react";
import { ArrowUp, ArrowDown } from "lucide-react";
import { api } from "./api";
import { useTranslation } from "./interface-language.mjs";
import { appendTraffic, trafficRate } from "./workbench-home-state.mjs";

const emptyTraffic = {rates: null, history: []};
const TrafficContext = createContext(emptyTraffic);
export const useNetworkTraffic = () => useContext(TrafficContext);

export function speedLabel(value) {
  if (value == null) return "—";
  if (value < 1024) return `${Math.round(value)} B/s`;
  if (value < 1024 ** 2) return `${(value / 1024).toFixed(1)} KiB/s`;
  if (value < 1024 ** 3) return `${(value / 1024 ** 2).toFixed(1)} MiB/s`;
  return `${(value / 1024 ** 3).toFixed(1)} GiB/s`;
}

export function NetworkTrafficProvider({ enabled, scope, children }) {
  const [sample, setSample] = useState(null);
  useEffect(() => {
    if (!enabled) return;
    let request, timer, previous = null, disposed = false;
    const measure = async () => {
      request = new AbortController();
      const timeout = setTimeout(() => request.abort(), 4000);
      try {
        const result = await api("/proxy/connections", undefined, undefined, {}, { signal: request.signal });
        if (disposed) return;
        const current = { up: result.uploadTotal, down: result.downloadTotal, time: performance.now() };
        const rates = trafficRate(previous, current);
        previous = current;
        setSample(last => ({ scope, rates, history: appendTraffic(last?.scope === scope ? last.history : [], current.time, rates?.down) }));
      } catch {
        if (disposed) return;
        previous = null;
        setSample(null);
      } finally {
        clearTimeout(timeout);
        if (!disposed) timer = setTimeout(measure, 1000);
      }
    };
    setSample(null);
    measure();
    return () => { disposed = true; request.abort(); clearTimeout(timer); };
  }, [enabled, scope]);

  return <TrafficContext.Provider value={enabled && sample?.scope === scope ? sample : emptyTraffic}>{children}</TrafficContext.Provider>;
}

export function NetworkSpeed() {
  const tr = useTranslation();
  const {rates} = useNetworkTraffic();
  return (
    <span className="status-network-speed" role="group" aria-label={tr("代理实时速度")}>
      <span><ArrowUp size={12} role="img" aria-label={tr("上行速度")} tabIndex={0} /><span>{speedLabel(rates?.up)}</span></span>
      <span><ArrowDown size={12} role="img" aria-label={tr("下行速度")} tabIndex={0} /><span>{speedLabel(rates?.down)}</span></span>
    </span>
  );
}
