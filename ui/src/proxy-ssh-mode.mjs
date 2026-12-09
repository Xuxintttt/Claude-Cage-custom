const valid = (mode) => mode === "shared" || mode === "independent";

export function sshModeState(node, draft) {
  if (node?.type !== "ssh") return null;
  const saved = valid(node.ssh_mode) ? node.ssh_mode : "shared";
  const value = valid(draft) ? draft : saved;
  return { value, saved, applied: valid(node.ssh_mode_applied) ? node.ssh_mode_applied : "",
    dirty: value !== saved, pending: Boolean(node.ssh_mode_pending) };
}

export function sshModeSavePayload(node, mode) {
  if (node?.type !== "ssh" || !node.sourceID || !node.id || !valid(mode)) throw new Error("SSH 连接方式无效");
  return { id: node.sourceID, node_id: node.id, ssh_mode: mode };
}
