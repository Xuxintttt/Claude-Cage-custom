// The trusted controller can manage only files staged by Cage's CDP GUID
// download policy. URLs, cookies, and unrelated browser downloads stay private.
globalThis.manageCageDownloads = async ({ action, ids }) => {
  const guid = /^[a-f\d]{8}(?:-[a-f\d]{4}){3}-[a-f\d]{12}$/i;
  if (!["list", "pause", "resume", "cancel"].includes(action) || !Array.isArray(ids) ||
      ids.length > 150 || ids.some(id => typeof id !== "string" || !guid.test(id)) ||
      (action !== "list" && ids.length !== 1)) throw new Error("下载操作无效。");
  const root = "/home/cage-browser/Downloads/";
  const wanted = new Set(ids);
  if (!ids.length) return [];
  // Filter at the browser API boundary: long download history must not push an
  // older active transfer outside an arbitrary first page of history.
  const filenameRegex = "^/home/cage-browser/Downloads/(" + [...wanted].join("|") + ")$";
  const items = (await chrome.downloads.search({ filenameRegex, limit: wanted.size }))
    .filter(item => item.filename.startsWith(root) && wanted.has(item.filename.slice(root.length)));
  const snapshot = item => ({
    id: item.filename.slice(root.length), state: item.state, paused: item.paused === true,
    canResume: item.canResume === true, receivedBytes: item.bytesReceived, totalBytes: item.totalBytes,
    ...(item.error ? {error:item.error} : {}),
  });
  if (action === "list") return items.map(snapshot);
  const item = items.find(item => item.filename === root + ids[0]);
  if (!item) throw new Error("浏览器下载不存在，请从原网页重新下载。");
  if (action === "pause" && item.state !== "in_progress") throw new Error("当前下载不能暂停。");
  if (action === "resume" && !item.canResume) throw new Error("当前下载无法继续，请从原网页重新下载。");
  await chrome.downloads[action](item.id);
  const [updated] = await chrome.downloads.search({id:item.id});
  if (!updated || updated.filename !== root + ids[0]) throw new Error("下载状态已变化，请刷新后重试。");
  return [snapshot(updated)];
};
