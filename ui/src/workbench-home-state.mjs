export function recentSessions(sessions, tabs) {
  const terminals = tabs.filter(tab => tab.kind === "terminal");
  const live = new Map(terminals.filter(tab => tab.cli_session_id && !tab.closed)
    .map(tab => [tab.cli_session_id, tab]));
  const known = new Set(sessions.map(session => session.id));
  const ordered = sessions.map(session => ({ session, tab: live.get(session.id) }))
    .sort((a, b) => (Date.parse(b.session.updated_at) || 0) - (Date.parse(a.session.updated_at) || 0));
  return ordered.concat(terminals.filter(tab => !known.has(tab.cli_session_id)).map(tab => ({tab})));
}

export function currentExit(proxy, networkMode) {
  if (!proxy?.running || !proxy.active || proxy.route_error || networkMode !== "open") return null;
  const node = proxy.sources?.flatMap(source => source.nodes || []).find(node => node.id === proxy.selected);
  return node && !node.blocked_reason ? { node, mode: proxy.selected_ssh_mode || "" } : null;
}

export function trafficRate(previous, current) {
  if (!previous || !current) return null;
  const seconds = (current.time - previous.time) / 1000;
  if (!(seconds > 0 && seconds <= 5)) return null;
  if (!["up", "down"].every(key => Number.isFinite(current[key]) && Number.isFinite(previous[key])
    && previous[key] >= 0 && current[key] >= previous[key])) return null;
  return { up: (current.up - previous.up) / seconds, down: (current.down - previous.down) / seconds };
}

export function resourceUsage(data, now = Date.now()) {
  const obs = data?.observation;
  const age = now - Date.parse(obs?.observed_at);
  if (!data?.running || data.runtime === "container" || data.resource_error || obs?.error || !(age >= 0 && age < 10000)) return {};
  const usage = {};
  if (Number.isFinite(obs.cpu_percent) && obs.cpu_percent >= 0 && obs.cpu_percent <= 100) usage.cpu = obs.cpu_percent;
  const guest = obs.guest;
  const valid = (used, total) => Number.isFinite(used) && Number.isFinite(total) && total > 0 && used >= 0 && used <= total;
  if (guest && valid(guest.available_bytes, guest.total_bytes)) usage.memory = [guest.total_bytes - guest.available_bytes, guest.total_bytes];
  if (guest && valid(guest.disk_used_bytes, guest.disk_total_bytes)) usage.disk = [guest.disk_used_bytes, guest.disk_total_bytes];
  return usage;
}

export function appendTraffic(history, time, value) {
  if (!Number.isFinite(value)) return [];
  return [...history.filter(point => point.time >= time - 60000), {time, value}];
}

export function transitHops(proxy, networkMode) {
  if (!currentExit(proxy, networkMode)) return [];
  const nodes = new Map(proxy.sources.flatMap(source => (source.nodes || []).map(node => [node.id,node.name])));
  const ids = proxy.route_hops?.length
    ? proxy.route_hops.map(hop => hop.relay ? hop.active_node_id : hop.node_id) : proxy.route || [];
  return ids.slice(0,-1).map(id => nodes.get(id) || null);
}
