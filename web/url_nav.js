function normalizeLocalPath(rawPath) {
  if (!rawPath) {
    return '';
  } else {
    const collapsed = rawPath.replace(/\/+/g, '/');
    if (collapsed.length > 1 && collapsed.endsWith('/')) {
      return collapsed.slice(0, -1);
    } else {
      return collapsed;
    }
  }
}

function parseNavigableURL(rawInput) {
  const trimmed = (rawInput || '').trim();
  if (!trimmed) {
    return null;
  } else if (trimmed.startsWith('/')) {
    return {
      scheme: 'file',
      raw: trimmed,
      path: normalizeLocalPath(trimmed),
      trailingSlash: trimmed.endsWith('/') && trimmed.length > 1
    };
  } else {
    const schemeMatch = trimmed.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/(.*)$/);
    if (!schemeMatch) {
      return null;
    } else {
      const scheme = schemeMatch[1].toLowerCase();
      if (scheme === 'http' || scheme === 'https') {
        return null;
      } else if (scheme === 'file') {
        try {
          const parsed = new URL(trimmed);
          const decodedPath = decodeURIComponent(parsed.pathname || '/');
          return {
            scheme: 'file',
            raw: trimmed,
            path: normalizeLocalPath(decodedPath),
            trailingSlash: decodedPath.endsWith('/') && decodedPath.length > 1
          };
        } catch (error) {
          return { scheme: 'invalid', error: `Invalid file:// URL: ${error.message}` };
        }
      } else if (scheme === 's3') {
        return { scheme: 's3', raw: trimmed };
      } else if (scheme === 'k8s') {
        const rest = schemeMatch[2].split('#')[0].split('?')[0];
        const segments = rest.split('/').map(seg => {
          try {
            return decodeURIComponent(seg);
          } catch (_) {
            return seg;
          }
        }).filter(seg => seg.length > 0);
        if (segments.length === 0) {
          return { scheme: 'invalid', error: `Expected a Kubernetes context in "${trimmed}" (e.g. k8s://context/namespace/pods/name)` };
        } else {
          return {
            scheme: 'k8s',
            raw: trimmed,
            segments: segments,
            trailingSlash: rest.endsWith('/')
          };
        }
      } else {
        return null;
      }
    }
  }
}

window.isTreeNavURL = function isTreeNavURL(rawInput) {
  const parsed = parseNavigableURL(rawInput);
  return parsed !== null;
};

window.restoreTreePath = async function restoreTreePath(path, statusElement) {
  const status = statusElement || document.getElementById('bookmark-status');
  const rootEntries = window.rootRenderedResources || [];
  if (!Array.isArray(path) || path.length === 0) {
    throw new Error('Bookmark path is empty');
  } else {
    let current = rootEntries;
    for (let index = 0; index < path.length; index++) {
      const segment = path[index];
      const target = await findChildAcrossPages(
        current,
        candidate => candidate.name === segment.name && (!segment.kind || candidate.resource.kind === segment.kind),
        status,
        segment.name
      );
      if (!target || !target.handle) {
        throw new Error(`Could not find ${segment.name} (${segment.kind || 'unknown'}) in the current tree`);
      } else if (index === path.length - 1) {
        if (isExpandable(target.resource.kind) && target.resource.kind !== 'url') {
          await ensureNodeExpanded(target);
        } else {
          // Leaf node highlighted without expansion.
        }
        highlightTargetRow(target);
        if (status) {
          status.className = 'meta';
          status.textContent = `Opened ${segment.name}.`;
        } else {
          // Status readout optional.
        }
        return target;
      } else if (!isExpandable(target.resource.kind)) {
        throw new Error(`"${segment.name}" (${target.resource.kind}) cannot be expanded to reach descendants`);
      } else {
        current = await ensureNodeExpanded(target);
      }
    }
    return null;
  }
};

function clearTargetHighlights() {
  for (const el of document.querySelectorAll('.url-target-highlight')) {
    el.classList.remove('url-target-highlight');
  }
}

function highlightTargetRow(entry) {
  clearTargetHighlights();
  if (entry && entry.item) {
    entry.item.classList.add('url-target-highlight');
    entry.item.scrollIntoView({ behavior: 'smooth', block: 'center' });
  } else {
    // No DOM row available to scroll into view.
  }
}

async function ensureNodeExpanded(entry, selectedDriver = null) {
  if (!entry || !entry.item || !entry.handle) {
    throw new Error(`Cannot expand "${entry ? entry.name : 'unknown'}": missing runtime handle`);
  } else {
    const existing = entry.item.nextSibling;
    if (existing && existing.className === 'tree' && selectedDriver === null) {
      const hasError = existing.firstElementChild && existing.firstElementChild.classList.contains('error');
      if (!hasError) {
        return existing.renderedResources || [];
      } else {
        await expandResource(entry.item, entry.resource, entry.handle, entry.name, entry.path);
      }
    } else {
      // Expand node from collapsed state or with explicit filter.
    }
    await expandResource(entry.item, entry.resource, entry.handle, entry.name, entry.path, false, selectedDriver);
    const subTree = entry.item.nextSibling;
    if (!subTree || subTree.className !== 'tree') {
      return [];
    } else {
      const header = subTree.firstElementChild;
      if (header && header.classList.contains('error')) {
        throw new Error(header.textContent);
      } else {
        return subTree.renderedResources || [];
      }
    }
  }
}

async function findSegmentAcrossPages(entries, seg, isLast, trailingSlash, remainingJoined, status, label, maxPages = 20) {
  let currentEntries = entries || [];
  for (let page = 1; page <= maxPages; page++) {
    const resolved = findMatchingSegment(currentEntries, seg, isLast, trailingSlash, remainingJoined);
    if (resolved) {
      return resolved;
    } else {
      const nextPage = currentEntries.find(candidate => candidate.name === '[next page]' && candidate.handle && isExpandable(candidate.resource.kind));
      if (!nextPage) {
        const failure = currentEntries.find(entry => entry.resource.kind === 'error');
        if (failure) throw new Error(failure.name);
        return null;
      } else {
        if (status) {
          status.textContent = `Searching ${label} (page ${page + 1})...`;
        } else {
          // Status element optional.
        }
        currentEntries = await ensureNodeExpanded(nextPage);
      }
    }
  }
  return null;
}

async function findChildAcrossPages(entries, matcher, status, label, maxPages = 20) {
  let currentEntries = entries || [];
  for (let page = 1; page <= maxPages; page++) {
    const directMatch = currentEntries.find(matcher);
    if (directMatch) {
      return directMatch;
    } else {
      const nextPage = currentEntries.find(candidate => candidate.name === '[next page]' && candidate.handle && isExpandable(candidate.resource.kind));
      if (!nextPage) {
        const failure = currentEntries.find(entry => entry.resource.kind === 'error');
        if (failure) throw new Error(failure.name);
        return null;
      } else {
        if (status) {
          status.textContent = `Searching ${label} (page ${page + 1})...`;
        } else {
          // Status element optional.
        }
        currentEntries = await ensureNodeExpanded(nextPage);
      }
    }
  }
  return null;
}

function findMatchingSegment(entries, seg, isLast, trailingSlash, remainingJoined) {
  if (!entries || entries.length === 0) {
    return null;
  } else {
    if (!isLast || trailingSlash) {
      const dirMatch = entries.find(e => e.name === `${seg}/`);
      if (dirMatch) {
        return { entry: dirMatch, consumedAll: false };
      } else {
        // Fall through to exact segment match (directories or containers).
      }
    } else {
      // Final non-slash target prefers exact object/file match first.
    }
    const exactMatch = entries.find(e => e.name === seg);
    if (exactMatch) {
      return { entry: exactMatch, consumedAll: false };
    } else {
      const slashFallback = entries.find(e => e.name === `${seg}/`);
      if (slashFallback) {
        return { entry: slashFallback, consumedAll: false };
      } else if (remainingJoined && remainingJoined !== seg) {
        const flatMatch = entries.find(e => e.name === remainingJoined) || entries.find(e => e.name === `${remainingJoined}/`);
        if (flatMatch) {
          return { entry: flatMatch, consumedAll: true };
        } else {
          return null;
        }
      } else {
        return null;
      }
    }
  }
}

async function walkTreeSegments(startChildren, segments, trailingSlash, status, contextLabel, selectedDriver) {
  if (segments.length === 0) {
    return null;
  } else {
    let children = startChildren;
    let currentEntry = null;
    for (let i = 0; i < segments.length; i++) {
      const seg = segments[i];
      const isLast = i === segments.length - 1;
      const remainingJoined = segments.slice(i).join('/');
      if (status) {
        status.textContent = `Opening ${contextLabel}: ${segments.slice(0, i + 1).join('/')}...`;
      } else {
        // Optional status display.
      }
      const resolved = await findSegmentAcrossPages(
        children,
        seg,
        isLast,
        trailingSlash,
        remainingJoined,
        status,
        `${contextLabel}/${segments.slice(0, i).join('/')}`
      );
      if (!resolved) {
        throw new Error(`Could not find "${seg}" under ${contextLabel}${i > 0 ? '/' + segments.slice(0, i).join('/') : ''}`);
      } else {
        currentEntry = resolved.entry;
        if (resolved.consumedAll || isLast) {
          const driverOverride = selectedDriver && selectedDriver !== 'auto_driver' ? selectedDriver : null;
          if (currentEntry.handle && isExpandable(currentEntry.resource.kind) && currentEntry.resource.kind !== 'url') {
            await ensureNodeExpanded(currentEntry, driverOverride);
          } else {
            // Leaf node stops highlighted without driver expansion.
          }
          highlightTargetRow(currentEntry);
          return currentEntry;
        } else {
          if (!currentEntry.handle || !isExpandable(currentEntry.resource.kind)) {
            throw new Error(`"${currentEntry.name}" (${currentEntry.resource.kind}) cannot be expanded further to reach "${segments.slice(i + 1).join('/')}"`);
          } else {
            children = await ensureNodeExpanded(currentEntry);
          }
        }
      }
    }
    return currentEntry;
  }
}

async function openS3InTree(parsed, rootEntries, status, selectedDriver) {
  status.textContent = 'Opening ' + parsed.raw + '...';
  const response = await fetch('/api/openURL', {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({url: parsed.raw})
  });
  if (!response.ok) {
    throw new Error(await response.text());
  }
  const {resource, path, remaining = []} = await response.json();
  let target;
  try {
    let entries = rootEntries;
    for (const [index, name] of path.entries()) {
      const child = await findChildAcrossPages(entries, entry => entry.handle &&
        (entry.name === name || (index === 3 && entry.name.startsWith(name + ' ('))), status, name);
      if (!child) throw new Error(`Could not find ${name} under ${target?.name || 'Locations'}`);
      target = child;
      if (index < path.length - 1) {
        entries = await ensureNodeExpanded(target);
      }
    }
  } catch (error) {
    // A scoped profile may read the target without permission to enumerate a parent.
    target = rootEntries.find(entry => entry.name === resource.name && entry.handle);
  }
  if (!target) {
    const container = document.createElement('div');
    [target] = renderDirectory(container, [resource], []);
    document.getElementById('tree').append(...container.childNodes);
    rootEntries.push(target);
  }
  const override = remaining.length === 0 && resource.kind !== 'aws' && selectedDriver && selectedDriver !== 'auto_driver' ? selectedDriver : null;
  if (!override && remaining.length === 0 && resource.kind !== 'aws') {
    highlightTargetRow(target);
    status.textContent = `Selected ${parsed.raw} (${resource.size} bytes). Expand the file to read it.`;
    return;
  }
  const children = await ensureNodeExpanded(target, override);
  if (children.length === 1 && children[0].resource.kind === 'error') {
    throw new Error(children[0].name);
  }
  if (remaining.length > 0) {
    await walkTreeSegments(children, remaining, false, status, resource.name, selectedDriver);
  } else {
    highlightTargetRow(target);
  }
  status.textContent = 'Opened ' + parsed.raw;
}

async function openFileInTree(parsed, rootEntries, status, selectedDriver) {
  const rootInfo = window.datatreeRootInfo || { rootDirectory: '', homeDirectory: '' };
  const targetPath = normalizeLocalPath(parsed.path);
  let startChildren = rootEntries;
  let relSegments = [];

  if (rootInfo.rootDirectory) {
    const rootDir = normalizeLocalPath(rootInfo.rootDirectory);
    if (targetPath === rootDir) {
      status.textContent = `Already viewing root directory ${rootDir}`;
      return;
    } else if (rootDir === '/' && targetPath.startsWith('/')) {
      relSegments = targetPath.slice(1).split('/').filter(Boolean);
    } else if (targetPath.startsWith(`${rootDir}/`)) {
      relSegments = targetPath.slice(rootDir.length + 1).split('/').filter(Boolean);
    } else {
      throw new Error(`Path "${targetPath}" is outside opened root directory "${rootDir}". Start Datatree without a directory argument to browse all locations.`);
    }
  } else {
    const homeDir = normalizeLocalPath(rootInfo.homeDirectory || '');
    let startEntry = null;
    if (homeDir && (targetPath === homeDir || targetPath.startsWith(`${homeDir}/`))) {
      startEntry = rootEntries.find(e => e.name === 'HOME' && e.resource.kind === 'directory');
      if (startEntry) {
        relSegments = targetPath === homeDir ? [] : targetPath.slice(homeDir.length + 1).split('/').filter(Boolean);
      } else {
        // Fall back to filesystem root if HOME entry is unavailable.
      }
    } else {
      // Check mounted volumes or filesystem root below.
    }
    if (!startEntry) {
      startEntry = rootEntries.find(e => e.name === '/' && e.resource.kind === 'directory');
      if (!startEntry) {
        throw new Error(`Filesystem root "/" is not available to open "${targetPath}"`);
      } else {
        relSegments = targetPath.slice(1).split('/').filter(Boolean);
      }
    } else {
      // Matched HOME location entry.
    }
    if (relSegments.length === 0) {
      await ensureNodeExpanded(startEntry);
      highlightTargetRow(startEntry);
      status.textContent = `Opened ${targetPath}`;
      return;
    } else {
      status.textContent = `Opening ${startEntry.name}...`;
      startChildren = await ensureNodeExpanded(startEntry);
    }
  }

  await walkTreeSegments(startChildren, relSegments, parsed.trailingSlash, status, targetPath, selectedDriver);
  status.textContent = `Opened ${parsed.raw}`;
}

async function openK8sInTree(parsed, rootEntries, status, selectedDriver) {
  const k8sEntry = rootEntries.find(e => e.name === 'kubernetes' && e.resource.kind === 'kubernetes');
  if (!k8sEntry) {
    throw new Error('Kubernetes browsing entry ("kubernetes") is not available');
  } else {
    status.textContent = 'Loading Kubernetes contexts...';
    const contexts = await ensureNodeExpanded(k8sEntry);
    await walkTreeSegments(contexts, parsed.segments, parsed.trailingSlash, status, 'k8s:/', selectedDriver);
    status.textContent = `Opened ${parsed.raw}`;
  }
}

window.openTreeURL = async function openTreeURL(rawURL, statusElement, selectedDriver = '') {
  const status = statusElement || document.getElementById('url-status');
  const parsed = parseNavigableURL(rawURL);
  if (!parsed) {
    throw new Error(`"${rawURL}" is not a tree-navigable URL`);
  } else if (parsed.scheme === 'invalid') {
    status.className = 'error';
    status.textContent = parsed.error;
    throw new Error(parsed.error);
  } else {
    const clearBtn = document.getElementById('speedsearch-clear');
    if (clearBtn && !clearBtn.hidden) {
      clearBtn.click();
    } else {
      // No active Speedsearch filter to clear.
    }
    const rootEntries = window.rootRenderedResources || [];
    if (rootEntries.length === 0) {
      const msg = 'Tree is not loaded yet; wait a moment and try again';
      status.className = 'error';
      status.textContent = msg;
      throw new Error(msg);
    } else {
      status.className = 'meta';
      try {
        if (parsed.scheme === 's3') {
          await openS3InTree(parsed, rootEntries, status, selectedDriver);
        } else if (parsed.scheme === 'file') {
          await openFileInTree(parsed, rootEntries, status, selectedDriver);
        } else if (parsed.scheme === 'k8s') {
          await openK8sInTree(parsed, rootEntries, status, selectedDriver);
        } else {
          throw new Error(`Unsupported tree URL scheme "${parsed.scheme}"`);
        }
      } catch (error) {
        status.className = 'error';
        status.textContent = `Could not open ${rawURL}: ${error.message}`;
        throw error;
      }
    }
  }
};
