import { useLocation, useNavigate } from 'react-router';
import type { FileRequest, FileTarget } from '../components/fileviewer/linkText';

export function taskPath(id: string) {
  return `/tasks/${encodeURIComponent(id)}`;
}

// Only semantic opens push. The depth records how far back the original
// task is, so dismissing a nested review never traps Back at a direct URL.
export function useReview(task?: string, session?: string) {
  const location = useLocation();
  const navigate = useNavigate();
  const query = new URLSearchParams(location.search);
  const panel = query.get('panel') === 'changes';
  const base = task ? taskPath(task) : '/';
  const inspector = () => new URLSearchParams(panel ? { panel: 'changes' } : {});
  const depth: number = location.state?.reviewDepth ?? 0;
  const fileDepth: number = location.state?.fileDepth ?? 0;
  const path = query.get('diff');
  const root = query.get('root');
  const files = query.getAll('file');
  const changes = !!session && (query.get('view') === 'changes' || !!path);
  function visit(
    pathname: string,
    params: URLSearchParams,
    replace = false,
    level = replace ? depth : depth + 1,
    fileLevel = 0,
  ) {
    void navigate(
      { pathname, search: params.toString() },
      { replace, state: { reviewDepth: level, fileDepth: fileLevel } },
    );
  }
  function select(target: string, showChanges = false) {
    if (session === target && showChanges === changes && !path) return;
    const params = inspector();
    if (showChanges) params.set('view', 'changes');
    visit(`${task ? base : ''}/sessions/${encodeURIComponent(target)}`, params);
  }
  function tab(showChanges: boolean) {
    if (!session && !path && showChanges === panel) return;
    visit(base, new URLSearchParams(showChanges ? { panel: 'changes' } : {}), false, 0);
  }
  function diff(checkout: string, file: string, member?: string) {
    const params = inspector();
    if (member) params.set('view', 'changes');
    else params.set('panel', 'changes');
    params.set('root', checkout);
    params.set('diff', file);
    visit(
      member ? location.pathname : base,
      params,
      !!path && root === checkout && member === session,
    );
  }
  function openFile(request: FileRequest, item?: string) {
    const params = new URLSearchParams(query);
    const { entryIndex, rawTarget, toolArgIndex } = request.sourceRef;
    params.set('source', String(entryIndex));
    params.set('file', rawTarget);
    if (item) params.set('item', item);
    if (toolArgIndex !== undefined) params.set('arg', String(toolArgIndex));
    visit(location.pathname, params, false, depth + 1, 1);
  }
  function nestedFile(target: FileTarget) {
    if (!target.rawTarget) return;
    const params = new URLSearchParams(query);
    params.append('file', target.rawTarget);
    visit(location.pathname, params, false, depth + 1, fileDepth + 1);
  }
  function close() {
    if (depth) void navigate(-depth);
    else visit(base, inspector(), true, 0);
  }
  function back() {
    if (depth) {
      void navigate(-1);
      return;
    }
    const params = new URLSearchParams(query);
    if (files.length) {
      params.delete('file');
      for (const file of files.slice(0, -1)) params.append('file', file);
      if (files.length === 1) for (const key of ['arg', 'item', 'source']) params.delete(key);
    } else if (path) {
      params.delete('diff');
      params.delete('root');
    } else if (changes) params.delete('view');
    else return close();
    visit(location.pathname, params, true, 0);
  }
  function closeFiles() {
    if (fileDepth) void navigate(-fileDepth);
    else visit(location.pathname, inspector(), true, 0);
  }
  return {
    panel,
    inTask: location.pathname.startsWith('/tasks/'),
    changes,
    root,
    path,
    select,
    tab,
    diff,
    back,
    close,
    files,
    openFile,
    nestedFile,
    closeFiles,
    query,
  };
}

export type Review = ReturnType<typeof useReview>;
