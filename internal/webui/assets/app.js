'use strict';

(() => {
  const $ = (id) => document.getElementById(id);
  const state = { csrf: '', connected: false, listing: null, selected: null, preset: 'custom', view: 'grid', watched: 'all', busy: false, serial: 0, retry: null, toastTimer: null };
  Object.assign(state, { section: 'folders', catalog: null, pollTimer: null, pollController: null, movieEpoch: 0, movieSort: 'title' });
  let identifying = false, searchController = null, searchEpoch = 0, restoreFocus = null;
  const show = (id, visible) => { $(id).hidden = !visible; };
  const text = (id, value) => { $(id).textContent = value; };

  function renderAccount(username = '') {
    const name = username.trim() || 'Anonymous';
    text('account-username', name);
    $('account-username').title = name;
    text('account-avatar', Array.from(name)[0].toLocaleUpperCase());
  }

  function listing(value) {
    if (!value || typeof value.name !== 'string' || !Array.isArray(value.breadcrumbs) || !Array.isArray(value.entries) || !value.breadcrumbs.length) throw new Error('The server returned an invalid folder listing.');
    for (const item of value.breadcrumbs) {
      if (typeof item.id !== 'string' || typeof item.name !== 'string') throw new Error('The server returned invalid breadcrumbs.');
    }
    for (const item of value.entries) {
      if (typeof item.id !== 'string' || typeof item.name !== 'string' || typeof item.directory !== 'boolean' || typeof item.video !== 'boolean' || typeof item.watched !== 'boolean' || !Number.isFinite(item.size) || item.size < 0) throw new Error('The server returned an invalid file entry.');
    }
    return value;
  }

  async function request(path, body, signal) {
    if (body !== undefined && !state.csrf) throw new Error('Your session is not ready. Reload the page to start a new session.');
    const response = await fetch(`/api/${path}`, {
      method: body === undefined ? 'GET' : 'POST', credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal,
      headers: body === undefined ? { Accept: 'application/json' } : { Accept: 'application/json', 'Content-Type': 'application/json', 'X-Arag-CSRF': state.csrf },
      ...(body === undefined ? {} : { body: JSON.stringify(body) })
    });
    let data;
    try { data = await response.json(); } catch { throw new Error('The server returned an unreadable response. Please try again.'); }
    if (!response.ok) throw new Error(typeof data?.error === 'string' ? data.error : `Request failed (${response.status}).`);
    if (typeof data?.error === 'string' && !path.startsWith('movies') && !path.startsWith('tv-shows')) throw new Error(data.error);
    return data;
  }

  function lock(busy) {
    state.busy = busy;
    $('main').setAttribute('aria-busy', String(busy));
    document.querySelectorAll('button').forEach((button) => { button.disabled = busy; });
    $('credentials').disabled = busy || !state.csrf;
    $('filter').disabled = busy;
    $('movie-sort').disabled = busy;
    show('loading', busy);
    updateControls();
  }

  function updateControls() {
    const active = libraryActive();
    show('tv-scan', state.connected && state.section === 'tv-shows');
    $('tv-scan').disabled = state.busy || active;
    $('refresh').disabled = state.busy || (state.section !== 'folders' && active);
    show('library-options', state.connected && state.section === 'movies');
    show('refresh-metadata', state.connected && state.section === 'movies');
    $('refresh-metadata').disabled = state.busy || !state.csrf || !state.tmdbConfigured || active;
    $('sync-stop').disabled = state.busy || !active;
    show('sync-stop', active);
    if (state.selected) {
      $('play').disabled = state.busy || !state.selected.video;
      $('mark').disabled = state.busy || !state.selected.video;
    }
    $('identify').disabled = state.busy || !state.tmdbConfigured;
  }

  const observedSyncs = new Set(), notifiedSyncs = new Set(), dismissedSyncs = new Set();
  function libraryActive() {
    return Boolean(state.catalog?.scanning || state.catalog?.identification?.running || state.catalog?.sync?.running);
  }

  function renderIdentification() {
    const value = state.catalog, sync = value?.sync, job = value?.identification;
    const movie = state.connected && state.section !== 'folders';
    show('sync-help', movie);
    const active = libraryActive();
    let message = '';
    if (job?.refreshing && job.running) state.refreshObserved = true;
    if (job?.refreshing && !job.running && state.refreshObserved) {
      state.refreshObserved = false;
      toast(job.error ? `Metadata refresh failed: ${job.error}` : job.stopped ? 'Movie metadata refresh stopped' : `Movie metadata refresh completed · ${job.identified} refreshed`);
    }
    if (active) message = value.scanning || sync?.phase === 'scanning'
      ? `Scanning · ${value.scanned} folders checked`
      : `${job?.refreshing ? 'Refreshing movie metadata' : (state.section === 'tv-shows' ? 'Identifying shows' : 'Identifying movies')} · ${job?.processed || 0} / ${job?.total || 0}`;
    else if (job?.refreshing && job.error) message = `Metadata refresh failed: ${job.error}`;
    else if (!job?.refreshing && sync?.phase === 'error' && !dismissedSyncs.has(sync.id)) message = `Library sync failed: ${sync.error || 'Please try again.'}`;
    else if (!sync?.id && value?.error) message = `Scan error: ${value.error}`;
    show('sync-status', movie && Boolean(message));
    text('sync-message', message);
    show('sync-dismiss', !active && sync?.phase === 'error');
    updateControls();
  }

  function observeSync(sync) {
    if (!sync?.id) return;
    if (sync.running) observedSyncs.add(sync.id);
    else if (['completed', 'stopped', 'error'].includes(sync.phase) && !notifiedSyncs.has(sync.id)) {
      notifiedSyncs.add(sync.id);
      if (observedSyncs.has(sync.id) && sync.phase !== 'error') {
        const value = state.catalog, job = value.identification;
        const summary = `Library sync completed · ${value.entries.length} ${state.section === 'tv-shows' ? 'titles' : 'movies'}${value.tmdbConfigured ? ` · ${job.identified} identified · ${job.unmatched} unmatched` : ''}`;
        toast(sync.phase === 'stopped' ? 'Library sync stopped' : summary);
      }
    }
  }

  async function action(label, work, retry = null) {
    if (state.busy) return;
    stopPolling();
    const serial = ++state.serial;
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 30000);
    state.retry = null;
    show('error', false);
    text('loading-text', label);
    lock(true);
    try {
      await work(controller.signal, () => serial === state.serial);
    } catch (error) {
      if (serial !== state.serial) return;
      // Connection errors are deliberately generic: a server may echo credentials.
      text('error-text', label === 'Connecting…' ? 'Could not connect. Check the server URL and credentials, then submit the form again.' : error.name === 'AbortError' ? 'The request timed out. Check your connection and try again.' : error instanceof TypeError ? 'Could not reach the server. Check your connection and try again.' : error.message);
      if (identifying) text('identify-status', $('error-text').textContent);
      state.retry = retry;
      show('retry', Boolean(retry));
      show('error', true);
    } finally {
      clearTimeout(timeout);
      if (serial === state.serial) {
        lock(false);
        schedulePoll();
        if (state.selected) {
          $('play').disabled = !state.selected.video;
          $('mark').disabled = !state.selected.video;
          $('identify').disabled = !state.tmdbConfigured;
        }
      }
    }
  }

  function toast(message) {
    clearTimeout(state.toastTimer);
    text('toast', `✓ ${message}`);
    show('toast', true);
    state.toastTimer = setTimeout(() => show('toast', false), 4500);
  }

  function screens() {
    show('sidebar', state.connected);
    show('connect', !state.connected);
    show('browser', state.connected && !state.selected);
    show('detail', state.connected && Boolean(state.selected));
    renderIdentification();
  }

  function size(bytes) {
    if (bytes === 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
    return `${new Intl.NumberFormat('en', { maximumFractionDigits: index ? 1 : 0 }).format(bytes / 1024 ** index)} ${units[index]}`;
  }

  function kind(entry) { return entry.directory ? 'Folder' : entry.video ? 'Video' : 'File'; }
  function glyph(entry) { return entry.directory ? '▱' : entry.video ? '▶' : '≡'; }
  function element(tag, className, value) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (value !== undefined) node.textContent = value;
    return node;
  }

  const movieCollator = new Intl.Collator('en', { sensitivity: 'base', numeric: true });

  function movieSortValue(entry, sort) {
    const metadata = entry.metadata;
    if (sort === 'year') return /^\d{4}$/.test(metadata?.year || '') && Number(metadata.year) > 0 ? Number(metadata.year) : null;
    if (sort === 'rating') return Number.isFinite(metadata?.voteAverage) && metadata.voteAverage >= 0 && metadata.voteAverage <= 10 && metadata.voteCount > 0 ? metadata.voteAverage : null;
    return metadata?.title?.trim() || entry.name;
  }

  function compareMovies(a, b) {
    const sort = state.movieSort;
    const left = movieSortValue(a, sort), right = movieSortValue(b, sort);
    if (left === null && right !== null) return 1;
    if (right === null && left !== null) return -1;
    const order = left === null ? 0 : sort === 'year' || sort === 'rating' ? right - left : movieCollator.compare(left, right);
    return order || movieCollator.compare(movieSortValue(a, 'title'), movieSortValue(b, 'title')) || movieCollator.compare(a.name, b.name) || movieCollator.compare(a.id, b.id);
  }

  function movieHighlights(metadata) {
    const parts = [];
    if (Number.isFinite(metadata?.voteAverage) && metadata.voteAverage >= 0 && metadata.voteAverage <= 10 && Number.isFinite(metadata.voteCount) && metadata.voteCount > 0) {
      parts.push({ className: 'movie-rating', text: `★ ${new Intl.NumberFormat('en', { maximumFractionDigits: 1 }).format(metadata.voteAverage)}`, label: `TMDB rating: ${metadata.voteAverage} out of 10` });
    }
    if (Number.isInteger(metadata?.runtime) && metadata.runtime > 0) {
      const hours = Math.floor(metadata.runtime / 60), minutes = metadata.runtime % 60;
      parts.push({ className: 'movie-runtime', text: [hours ? `${hours}h` : '', minutes ? `${minutes}m` : ''].filter(Boolean).join(' '), label: `Runtime: ${metadata.runtime} minutes` });
    }
    return parts;
  }

  function renderEntries() {
    if (!state.listing) return;
    const focusedToggle = document.activeElement?.className === 'quick-watched';
    const focused = document.activeElement?.closest('#entries .entry')?.dataset.id || (focusedToggle ? document.activeElement.parentElement?.children[0].dataset.id : null);
    const query = $('filter').value.trim().toLocaleLowerCase();
    const entries = state.listing.entries.filter((entry) => `${entry.name} ${entry.metadata?.title || ''}`.toLocaleLowerCase().includes(query) && (state.watched === 'all' || (!entry.directory && entry.watched === (state.watched === 'watched'))));
    if (state.section !== 'folders') entries.sort(compareMovies);
    const container = $('entries');
    container.replaceChildren();
    container.className = `entries ${state.view}`;
    container.dataset.section = state.section;
    for (const entry of entries) {
      const button = element('button', `entry${entry.directory ? ' folder' : ''}`);
      button.type = 'button';
      button.dataset.id = entry.id;
      button.dataset.watched = String(!entry.directory && entry.watched);
      button.title = entry.tvShow ? entry.name : state.section === 'tv-shows' ? `Unrecognized video: ${entry.name}` : entry.name;
      const entryLabel = `${entry.name}, ${kind(entry)}${entry.directory ? '' : `, ${size(entry.size)}, ${entry.watched ? 'watched' : 'unwatched'}`}`;
      button.setAttribute('aria-label', entryLabel);
      const art = element('span', 'art');
      art.setAttribute('aria-hidden', 'true');
      if (!entry.video) art.append(element('span', 'kind', kind(entry)));
      art.append(element('span', 'glyph', glyph(entry)), element('span', 'badge', !entry.directory && entry.watched ? '✓ Watched' : ''));
      if (state.section !== 'folders') poster(art, entry.metadata);
      button.append(art, element('span', 'entry-name', state.section !== 'folders' && entry.metadata ? entry.metadata.title : entry.name));
      if (state.section !== 'folders' && state.view === 'grid') {
        const parts = movieHighlights(entry.metadata);
        if (parts.length) {
          const highlights = element('span', 'movie-highlights');
          parts.forEach((part, index) => {
            if (index) highlights.append(element('span', 'movie-separator', ' · '));
            highlights.append(element('span', part.className, part.text));
          });
          button.append(highlights);
          button.setAttribute('aria-label', `${entryLabel}, ${parts.map(part => part.label).join(', ')}`);
        }
      }
      if (entry.tvShow) button.append(watchProgress(entry.progressWatched, entry.total, `${entry.name}: present episodes watched`));
      button.append(element('span', 'entry-meta', entry.tvShow ? `${entry.progressWatched} / ${entry.total} present episodes watched` : entry.directory ? 'Folder · Open to browse' : `${state.section !== 'folders' && entry.metadata?.year ? entry.metadata.year + ' · ' : ''}${state.section === 'tv-shows' ? 'Unrecognized · ' : ''}${size(entry.size)} · ${entry.watched ? 'Watched' : 'Unwatched'}`));
      button.addEventListener('click', () => open(entry));
      const card = element('div', 'entry-card');
      card.append(button);
      if (entry.video && !entry.directory) {
        const toggle = element('button', 'quick-watched');
        const icon = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
        for (const [name, value] of Object.entries({ viewBox: '0 0 24 24', 'aria-hidden': 'true', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.8', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' })) icon.setAttribute(name, value);
        const check = document.createElementNS('http://www.w3.org/2000/svg', 'path');
        check.setAttribute('d', 'm5 12 4 4L19 6');
        icon.append(check);
        toggle.append(icon);
        toggle.type = 'button';
        toggle.title = entry.watched ? 'Mark as unwatched' : 'Mark as watched';
        toggle.setAttribute('aria-label', `${toggle.title}: ${entry.metadata?.title || entry.name}`);
        toggle.setAttribute('aria-pressed', String(entry.watched));
        toggle.addEventListener('click', () => setWatched(entry, true));
        card.append(toggle);
      }
      container.append(card);
    }
    if (focused) {
      const card = [...container.children].find(card => card.children[0].dataset.id === focused);
      (focusedToggle ? card?.children[1] : card?.children[0])?.focus();
    }
    text('count', `${state.listing.entries.length} ${state.listing.entries.length === 1 ? 'item' : 'items'} ${state.section !== 'folders' ? 'in your library' : 'in this folder'}${query || state.watched !== 'all' ? ` · ${entries.length} shown` : ''}`);
    show('empty', entries.length === 0);
    const filtered = Boolean(query || state.watched !== 'all');
    text('empty-title', filtered ? 'No matching files' : state.section === 'tv-shows' ? 'No TV shows or unrecognized videos' : state.section !== 'folders' ? (state.catalog?.scanning ? 'Scanning for movies…' : 'No movies yet') : 'This folder is empty');
    text('empty-description', filtered ? 'Try another filter. Watched filters show files only, not folders.' : 'Files will appear here when they are added to your server.');
    show('clear-filter', filtered);
  }

  function renderListing(value, reset = false) {
    state.listing = listing(value);
    state.connected = true;
    if (reset) { $('filter').value = ''; state.selected = null; }
    sectionUI();
    text('folder-title', value.name || 'WebDAV');
    const parent = value.breadcrumbs.at(-2);
    show('parent', Boolean(parent));
    $('parent').title = parent ? `Back to ${parent.name}` : '';
    $('breadcrumbs').replaceChildren();
    value.breadcrumbs.forEach((crumb, index) => {
      if (index) $('breadcrumbs').append(element('span', '', '/'));
      const button = element('button', '', crumb.name);
      if (index === value.breadcrumbs.length - 1) button.setAttribute('aria-current', 'location');
      button.addEventListener('click', () => browse(crumb.id));
      $('breadcrumbs').append(button);
    });
    screens();
    renderEntries();
  }

  function browse(id) {
    action('Loading folder…', async (signal, current) => {
      const data = listing(await request('browse', { id }, signal));
      if (!current()) return;
      state.section = 'folders';
      state.selected = null;
      renderListing(data, true);
      $('main').focus();
    }, () => browse(id));
  }

  function goToParent() {
    if (state.busy || state.section !== 'folders') return;
    const parent = state.listing?.breadcrumbs.at(-2);
    if (parent) browse(parent.id);
  }

  function open(entry) {
    if (state.busy) return;
    if (entry.directory) { browse(entry.id); return; }
    state.listScroll = { left: globalThis.scrollX || 0, top: globalThis.scrollY || 0 };
    state.selected = entry;
    renderDetail();
    $('detail').getAnimations?.().forEach(animation => animation.cancel());
    if (!globalThis.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
      $('detail').animate?.([{ opacity: 0, transform: 'translateY(5px)' }, { opacity: 1, transform: 'translateY(0)' }], { duration: 180, easing: 'ease-out' });
    }
    $('back').focus({ preventScroll: true });
    globalThis.scrollTo({ left: 0, top: 0, behavior: 'instant' });
  }

  function renderDetail() {
    const entry = state.selected;
    if (!entry) return;
    screens();
    text('back', state.section === 'tv-shows' ? '← Back to TV Shows' : state.section === 'movies' ? '← Back to Movies' : '← Back to folder');
    renderEpisodes(entry);
    document.querySelector?.('.detail-playback')?.toggleAttribute?.('hidden', Boolean(entry.tvShow));
    document.querySelector?.('.detail-watch')?.toggleAttribute?.('hidden', Boolean(entry.tvShow));
    document.querySelector?.('.detail-file')?.toggleAttribute?.('hidden', Boolean(entry.tvShow));
    text('detail-name', entry.metadata?.title || entry.name);
    text('detail-filename', entry.name);
    renderMovieMetadata(entry.metadata);
    show('identification', state.section === 'movies' || Boolean(entry.tvShow));
    text('identify', `${entry.metadata ? 'Reidentify' : 'Identify'} ${entry.tvShow ? 'show' : 'movie'}`);
    $('identify').disabled = state.busy || !state.tmdbConfigured;
    show('unidentify', Boolean(entry.metadata));
    text('tmdb-note', state.tmdbConfigured ? '' : 'Movie identification is unavailable. Set ARAG_TMDB_TOKEN in the server environment and restart Arag.');
    text('detail-art', glyph(entry));
    poster($('detail-art'), entry.metadata);
    if (entry.tvShow && entry.metadata?.id) $('detail-tmdb').href = `https://www.themoviedb.org/tv/${entry.metadata.id}`;
    text('detail-size', size(entry.size));
    text('detail-type', kind(entry));
    text('detail-watched', entry.watched ? '✓ Watched' : 'Unwatched');
    text('mark', entry.watched ? 'Mark as unwatched' : 'Mark as watched');
    $('mark').setAttribute('aria-pressed', String(entry.watched));
    $('play').disabled = !entry.video;
    $('mark').disabled = !entry.video;
    text('play-note', entry.video ? 'Opens in IINA on this Mac. Nothing plays in the browser.' : 'This file is not recognized as a video. Playback is unavailable.');
  }

  function renderMovieMetadata(metadata = {}) {
    metadata = metadata || {};
    const validTMDBID = Number.isSafeInteger(metadata.id) && metadata.id > 0;
    if (validTMDBID) $('detail-tmdb').setAttribute('href', `https://www.themoviedb.org/movie/${metadata.id}`);
    else $('detail-tmdb').removeAttribute('href');
    show('detail-tmdb', validTMDBID);
    const strings = value => Array.isArray(value) ? value.filter(item => typeof item === 'string' && item.trim()).map(item => item.trim()) : [];
    const optionalText = (id, value) => { text(id, value); show(id, Boolean(value)); };
    const runtime = metadata.runtime;
    const duration = Number.isInteger(runtime) && runtime > 0
      ? [Math.floor(runtime / 60) ? `${Math.floor(runtime / 60)} h` : '', runtime % 60 ? `${runtime % 60} min` : ''].filter(Boolean).join(' ') : '';
    const year = typeof metadata.year === 'string' ? metadata.year.trim() : '';
    optionalText('detail-year', [year, duration, strings(metadata.genres).join(', ')].filter(Boolean).join(' · '));
    const validRating = Number.isFinite(metadata.voteAverage) && metadata.voteAverage >= 0 && metadata.voteAverage <= 10 && Number.isFinite(metadata.voteCount) && metadata.voteCount > 0;
    show('detail-rating', validRating || validTMDBID);
    text('detail-tmdb', validRating ? `TMDB ${new Intl.NumberFormat('en', { maximumFractionDigits: 1 }).format(metadata.voteAverage)} / 10 · ${new Intl.NumberFormat('en').format(metadata.voteCount)} votes` : validTMDBID ? 'TMDB' : '');
    show('detail-tmdb', validRating || validTMDBID);
    optionalText('detail-overview', typeof metadata.overview === 'string' ? metadata.overview : '');
    const directors = strings(metadata.directors), cast = strings(metadata.cast).slice(0, 4);
    text('detail-director-label', directors.length > 1 ? 'Directors' : 'Director');
    text('detail-directors', directors.join(', '));
    text('detail-cast', cast.join(', '));
    show('detail-director-row', directors.length > 0);
    show('detail-cast-row', cast.length > 0);
    show('detail-credits', directors.length > 0 || cast.length > 0);
  }

  function back() {
    if (state.busy) return;
    const id = state.selected?.id;
    state.selected = null;
    screens();
    const entry = [...$('entries').children].map(card => card.children[0]).find((node) => node.dataset.id === id);
    (entry || $('main')).focus({ preventScroll: true });
    globalThis.scrollTo({ ...(state.listScroll || { left: 0, top: 0 }), behavior: 'instant' });
  }

  function session() {
    action('Loading session…', async (signal, current) => {
      const data = await request('session', undefined, signal);
      if (!current()) return;
      if (typeof data?.csrf !== 'string' || !data.csrf || typeof data.connected !== 'boolean') throw new Error('The server returned an invalid session.');
      const directory = data.connected ? listing(data.directory) : null;
      state.tmdbConfigured = data.tmdbConfigured === true;
      state.csrf = data.csrf;
      state.connected = data.connected;
      if (directory) { renderAccount(directory.username); renderListing(directory, true); await enterMovies(signal, current); }
      else screens();
    }, session);
  }

  function tvCatalog(value) {
    if (!value || !Array.isArray(value.shows) || !Array.isArray(value.unrecognized)) throw new Error('The server returned an invalid TV catalog.');
    const shows = value.shows.map(show => {
      if (typeof show.id !== 'string' || typeof show.name !== 'string' || !Array.isArray(show.seasons)) throw new Error('The server returned an invalid TV show.');
      const episodes = show.seasons.flatMap(season => {
        if (!Array.isArray(season.episodes)) throw new Error('The server returned invalid episodes.');
        listing({ name: '', breadcrumbs: [{ id: '', name: '' }], entries: season.episodes });
        return season.episodes;
      });
      return { ...show, tvShow: true, directory: false, video: false, size: 0, total: episodes.length, progressWatched: episodes.filter(episode => episode.watched).length, watched: episodes.length > 0 && episodes.every(episode => episode.watched) };
    });
    return { ...value, entries: [...shows, ...value.unrecognized] };
  }

  async function enterTV(signal, current) {
    state.section = 'tv-shows';
    state.selected = null;
    state.catalog = null;
    $('filter').value = '';
    renderCatalog({ source: '', scanning: false, scanned: 0, error: '', updated: '', entries: [], shows: [], unrecognized: [] });
    text('empty-title', 'Loading TV shows…');
    const value = await request('tv-shows', undefined, signal);
    if (current()) renderCatalog(value);
  }

  function watchProgress(watched, total, label) {
    const progress = element('progress', 'watch-progress');
    progress.max = Math.max(1, total);
    progress.value = Math.max(0, Math.min(watched, total));
    progress.setAttribute('aria-label', label);
    progress.setAttribute('aria-valuetext', `${watched} / ${total} present episodes watched`);
    return progress;
  }

  function renderEpisodes(entry) {
    const container = $('tv-episodes');
    container.hidden = !entry.tvShow;
    if (!entry.tvShow) return;
    const focused = document.activeElement?.dataset.episode;
    const expanded = new Set([...container.querySelectorAll('details[open]')].map(node => node.dataset.season));
    container.replaceChildren();
    container.hidden = !entry.tvShow;
    if (!entry.tvShow) return;
    container.append(element('h2', '', 'Present episodes'), element('p', 'footnote', `${entry.progressWatched} / ${entry.total} present episodes watched. Only files on your server are listed.`));
    container.children[1].append(watchProgress(entry.progressWatched, entry.total, `${entry.name}: present episodes watched`));
    for (const season of entry.seasons) {
      const group = element('details', 'tv-season');
      group.dataset.season = String(season.number);
      group.open = expanded.has(String(season.number)) || (container.dataset.show !== entry.id && entry.seasons.length === 1);
      group.append(element('summary', '', `Season ${season.number} · ${season.episodes.filter(item => item.watched).length} / ${season.episodes.length} watched`));
      group.append(watchProgress(season.episodes.filter(item => item.watched).length, season.episodes.length, `Season ${season.number}: present episodes watched`));
      if (season.episodes.length) {
        const allWatched = season.episodes.every(episode => episode.watched);
        const toggle = element('button', 'tv-season-watched', allWatched ? 'Mark season as unwatched' : 'Mark season as watched');
        toggle.type = 'button';
        toggle.dataset.seasonWatched = String(season.number);
        toggle.setAttribute('aria-label', `${toggle.textContent}: Season ${season.number}`);
        toggle.setAttribute('aria-pressed', String(allWatched));
        toggle.disabled = state.busy;
        toggle.addEventListener('click', () => setSeasonWatched(entry.id, season.number, !allWatched));
        group.append(toggle);
      }
      for (const episode of season.episodes) {
        const row = element('div', 'tv-episode');
        row.append(element('span', '', `E${episode.episode} · ${episode.name}`));
        const play = element('button', '', '▶ Play');
        play.dataset.episode = episode.id;
        play.disabled = state.busy;
        play.addEventListener('click', () => action('Opening IINA…', async (signal, current) => {
          const result = await request('tv-shows/play', { id: episode.id }, signal);
          if (result?.ok !== true) throw new Error('Playback could not be confirmed.');
          if (current()) toast('Opened in IINA');
        }));
        const watched = element('button', '', episode.watched ? '✓ Watched' : 'Mark watched');
        watched.setAttribute('aria-pressed', String(episode.watched));
        watched.setAttribute('aria-label', `${episode.watched ? 'Mark unwatched' : 'Mark watched'}: ${episode.name}`);
        watched.disabled = state.busy;
        watched.addEventListener('click', () => setWatched(episode));
        row.append(play, watched);
        group.append(row);
      }
      container.append(group);
    }
    [...container.querySelectorAll('[data-episode]')].find(node => node.dataset.episode === focused)?.focus();
    container.dataset.show = entry.id;
  }

  async function setSeasonWatched(id, season, watched) {
    if (state.busy) return;
    await action('Updating season watch status…', async (signal, current) => {
      const value = await request('tv-shows/season-watched', { id, season, watched }, signal);
      if (!current()) return;
      renderCatalog(value);
      toast(watched ? 'Season marked as watched' : 'Season marked as unwatched');
    });
    if (state.section === 'tv-shows' && state.selected?.id === id) {
      [...$('tv-episodes').querySelectorAll('summary, button')].find(node => node.dataset.seasonWatched === String(season))?.focus();
    }
  }

  function catalog(value) {
    if (state.section === 'tv-shows') value = tvCatalog(value);
    if (!value || typeof value.source !== 'string' || typeof value.scanning !== 'boolean' || !Number.isFinite(value.scanned) || typeof value.error !== 'string' || typeof value.updated !== 'string' || !Array.isArray(value.entries)) throw new Error('The server returned an invalid movie catalog.');
    listing({ name: 'Movies', breadcrumbs: [{ id: '', name: 'Movies' }], entries: value.entries });
    const job = value.identification || {};
    const sync = value.sync || {};
    return { ...value, sync: { id: Number.isFinite(sync.id) ? sync.id : 0, running: sync.running === true, phase: typeof sync.phase === 'string' ? sync.phase : '', error: typeof sync.error === 'string' ? sync.error : '' }, identification: {
      refreshing: job.refreshing === true, running: job.running === true, stopped: job.stopped === true, error: typeof job.error === 'string' ? job.error : '',
      ...Object.fromEntries(['total', 'processed', 'identified', 'unmatched', 'skipped'].map(key => [key, Number.isFinite(job[key]) && job[key] >= 0 ? job[key] : 0]))
    } };
  }

  function sectionUI() {
    const movie = state.section !== 'folders';
    show('movie-sort-control', movie);
    $('movie-sort').value = state.movieSort;
    for (const id of ['movies', 'tv-shows', 'root']) {
      if (id === (state.section === 'folders' ? 'root' : state.section)) $(id).setAttribute('aria-current', 'page');
      else $(id).removeAttribute('aria-current');
    }
    show('breadcrumbs', !movie);
    show('movie-status', false);
    if (movie) show('parent', false);
    text('refresh', movie ? 'Sync library' : 'Refresh');
    text('filter-label', movie ? (state.section === 'tv-shows' ? 'Filter shows and unrecognized videos' : 'Filter movies') : 'Filter this folder');
    $('filter').placeholder = movie ? (state.section === 'tv-shows' ? 'Filter shows and unrecognized videos' : 'Filter movies') : 'Filter this folder';
    $('entries').setAttribute('aria-label', movie ? 'Movies' : 'Folder contents');
  }

  function renderCatalog(value) {
    state.catalog = catalog(value);
    observeSync(state.catalog.sync);
    if (typeof value.tmdbConfigured === 'boolean') state.tmdbConfigured = value.tmdbConfigured;
    if (state.selected) {
      state.selected = state.catalog.entries.find((entry) => entry.id === state.selected.id) || state.selected;
      renderDetail();
    }
    state.listing = { entries: state.catalog.entries.filter((entry) => (entry.video || entry.tvShow) && !entry.directory) };
    sectionUI();
    text('folder-title', state.section === 'tv-shows' ? 'TV Shows' : 'Movies');
    text('movie-status', `${value.scanning ? 'Scanning · ' : ''}${value.scanned} folders checked · ${state.listing.entries.length} videos · Source: ${value.source}${value.error ? ` · Scan error: ${value.error}. Try Scan / Refresh library again.` : ''}`);
    renderEntries();
    screens();
  }

  function stopPolling() {
    clearTimeout(state.pollTimer);
    state.pollController?.abort();
    state.pollController = null;
    state.movieEpoch++;
  }

  function schedulePoll() {
    clearTimeout(state.pollTimer);
    if (!state.connected || state.section === 'folders' || !(libraryActive()) || state.busy || identifying) return;
    const epoch = state.movieEpoch;
    state.pollTimer = setTimeout(async () => {
      const controller = new AbortController();
      state.pollController = controller;
      const timeout = setTimeout(() => controller.abort(), 15000);
      try {
        const value = catalog(await request(state.section, undefined, controller.signal));
        if (epoch === state.movieEpoch && !state.busy) renderCatalog(value);
      } catch (error) {
        if (epoch === state.movieEpoch) text('sync-message', 'Could not refresh library progress. Retrying…');
      } finally {
        clearTimeout(timeout);
        if (epoch === state.movieEpoch) { state.pollController = null; schedulePoll(); }
      }
    }, 1000);
  }

  async function enterMovies(signal, current) {
    state.section = 'movies';
    state.catalog = null;
    state.selected = null;
    $('filter').value = '';
    renderCatalog(state.catalog || { source: '', scanning: false, scanned: 0, error: '', updated: '', entries: [] });
    text('empty-title', 'Loading movies…');
    let value = catalog(await request('movies', undefined, signal));
    if (!current()) return;
    renderCatalog(value);
    if (!value.updated && !value.scanning && !value.error && !value.sync.id && !value.identification.running) {
      value = catalog(await request('movies/scan', {}, signal));
      if (current()) renderCatalog(value);
    }
  }

  function syncLibrary(stop = false) {
    if (state.section === 'folders' || state.busy || (!stop && libraryActive())) return;
    action(stop ? 'Stopping library sync…' : 'Starting library sync…', async (signal, current) => {
      const value = catalog(await request(stop ? (state.catalog?.identification?.refreshing ? 'movies/identify-stop' : `${state.section}/sync-stop`) : `${state.section}/sync`, {}, signal));
      if (current()) {
        if (value.sync.id) observedSyncs.add(value.sync.id);
        renderCatalog(value);
      }
    });
  }

  $('refresh-metadata').addEventListener('click', () => {
    if (state.section !== 'movies' || state.busy || !state.csrf || !state.tmdbConfigured || libraryActive()) return;
    action('Starting movie metadata refresh…', async (signal, current) => {
      const value = catalog(await request('movies/metadata/refresh', {}, signal));
      if (current()) { state.refreshObserved = true; renderCatalog(value); }
    });
  });

  $('sync-stop').addEventListener('click', () => syncLibrary(true));
  $('sync-dismiss').addEventListener('click', () => {
    dismissedSyncs.add(state.catalog?.sync.id);
    renderIdentification();
  });

  const revealedPosters = new Set();
  function poster(container, metadata) {
    if (!metadata?.posterPath) return;
    const image = element('img', 'poster');
    image.alt = '';
    image.loading = 'lazy';
    image.dataset.revealed = String(revealedPosters.has(metadata.posterPath));
    image.addEventListener('load', () => {
      image.dataset.revealed = 'true';
      if (revealedPosters.size >= 2048) revealedPosters.clear();
      revealedPosters.add(metadata.posterPath);
    });
    image.src = `/api/poster?path=${encodeURIComponent(metadata.posterPath)}`;
    image.addEventListener('error', () => { image.hidden = true; });
    container.append(image);
  }

  function closeIdentification() {
    identifying = false;
    searchEpoch++;
    searchController?.abort();
    $('identify-dialog').close();
    restoreFocus?.focus();
    schedulePoll();
  }

  async function searchMovies(initial = false) {
    searchController?.abort();
    const epoch = ++searchEpoch;
    const controller = new AbortController();
    searchController = controller;
    const timeout = setTimeout(() => controller.abort(), 30000);
    $('identify-results').replaceChildren();
    text('identify-status', state.section === 'tv-shows' ? 'Searching TV shows…' : 'Searching movies…');
    const body = { id: state.selected.id };
    if (!initial) { body.query = $('identify-query').value.trim(); body.year = $('identify-year').value.trim(); }
    try {
      const data = await request(`${state.section}/search`, body, controller.signal);
      if (epoch !== searchEpoch || !identifying) return;
      if (typeof data.query !== 'string' || typeof data.year !== 'string' || !Array.isArray(data.results)) throw new Error('The server returned invalid search results.');
      if (initial) { $('identify-query').value = data.query; $('identify-year').value = data.year; }
      text('identify-status', data.results.length ? 'Select a movie to associate with this file.' : 'No movies found. Try another title or year.');
      for (const movie of data.results) {
        if (!Number.isInteger(movie.id) || typeof movie.title !== 'string') continue;
        const button = element('button', 'movie-result');
        button.type = 'button';
        const art = element('span', 'result-art', '▶');
        poster(art, movie);
        button.append(art, element('span', '', `${movie.title} (${movie.year || 'Year unknown'})`));
        button.addEventListener('click', () => associate('identify', movie.id));
        $('identify-results').append(button);
      }
    } catch (error) {
      if (epoch === searchEpoch && identifying) text('identify-status', error.name === 'AbortError' ? 'Search timed out. Please try again.' : error.message);
    } finally { clearTimeout(timeout); }
  }

  function associate(endpoint, tmdbId) {
    const id = state.selected.id;
    action('Updating movie identification…', async (signal, current) => {
      const value = catalog(await request(`${state.section}/${endpoint}`, { id, ...(tmdbId === undefined ? {} : { tmdbId }) }, signal));
      if (!current()) return;
      renderCatalog(value);
      if (identifying) closeIdentification();
      renderDetail();
    });
  }

  $('identify').addEventListener('click', () => {
    if (state.busy || !state.selected || !state.tmdbConfigured) return;
    stopPolling();
    identifying = true;
    restoreFocus = document.activeElement;
    $('identify-query').value = '';
    $('identify-year').value = '';
    $('identify-dialog').showModal();
    $('identify-query').focus();
    searchMovies(true);
  });
  $('identify-close').addEventListener('click', () => { if (!state.busy) closeIdentification(); });
  $('identify-dialog').addEventListener('cancel', (event) => { event.preventDefault(); if (!state.busy) closeIdentification(); });
  $('identify-form').addEventListener('submit', (event) => { event.preventDefault(); if (!state.busy) searchMovies(); });
  for (const id of ['identify-query', 'identify-year']) $(id).addEventListener('input', () => {
    searchEpoch++; searchController?.abort(); $('identify-results').replaceChildren(); text('identify-status', 'Select Search to find movies.');
  });
  $('unidentify').addEventListener('click', () => associate('unidentify'));

  let customURL = '';
  function syncPreset() {
    const seed = state.preset === 'seedhost';
    $('url').readOnly = seed;
    $('url').required = !seed;
    $('username').required = seed;
    if (seed) $('url').value = $('username').value.trim() ? `https://mud.seedhost.eu/${encodeURIComponent($('username').value.trim())}/webdav` : '';
    $('url').placeholder = seed ? 'Enter your Seedhost username below' : 'https://example.com/webdav';
  }
  $('username').addEventListener('input', syncPreset);
  document.querySelectorAll('[data-preset]').forEach((button) => button.addEventListener('click', () => {
    if (state.preset === 'custom') customURL = $('url').value;
    state.preset = button.dataset.preset;
    if (state.preset === 'custom') $('url').value = customURL;
    document.querySelectorAll('[data-preset]').forEach((item) => item.setAttribute('aria-pressed', String(item === button)));
    syncPreset();
  }));

  $('connect-form').addEventListener('submit', (event) => {
    event.preventDefault();
    if (state.busy || !$('connect-form').reportValidity()) return;
    let url;
    try { url = new URL($('url').value); } catch { /* Report invalid URLs below. */ }
    if (!url || !['https:', 'http:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) {
      text('error-text', 'Use an HTTP or HTTPS URL without embedded credentials.'); show('retry', false); show('error', true); return;
    }
    action('Connecting…', async (signal, current) => {
      // No retry closure retains a password; failed connections require resubmission.
      const pending = request('connect', { preset: state.preset, url: $('url').value.trim(), username: $('username').value, password: $('password').value }, signal);
      $('password').value = '';
      const data = listing(await pending);
      if (!current()) return;
      renderAccount(data.username);
      renderListing(data, true);
      await enterMovies(signal, current);
      $('main').focus();
      toast('Connected to your server');
    });
  });

  $('filter').addEventListener('input', renderEntries);
  $('movie-sort').addEventListener('change', () => {
    const sort = $('movie-sort').value;
    if (!['title', 'year', 'rating'].includes(sort)) return;
    state.movieSort = sort;
    renderEntries();
  });
  document.querySelectorAll('[data-watched]').forEach((button) => button.addEventListener('click', () => {
    state.watched = button.dataset.watched;
    document.querySelectorAll('[data-watched]').forEach((item) => item.setAttribute('aria-pressed', String(item === button)));
    renderEntries();
  }));
  document.querySelectorAll('[data-view]').forEach((button) => button.addEventListener('click', () => {
    state.view = button.dataset.view;
    document.querySelectorAll('[data-view]').forEach((item) => item.setAttribute('aria-pressed', String(item === button)));
    renderEntries();
  }));
  $('clear-filter').addEventListener('click', () => {
    $('filter').value = '';
    document.querySelector('[data-watched="all"]').click();
    $('filter').focus();
  });
  $('root').addEventListener('click', () => browse(''));
  $('parent').addEventListener('click', goToParent);
  $('tv-scan').addEventListener('click', () => {
    if (state.section !== 'tv-shows' || libraryActive()) return;
    action('Scanning TV files…', async (signal, current) => {
      const value = await request('tv-shows/scan', {}, signal);
      if (current()) renderCatalog(value);
    });
  });
  $('tv-shows').addEventListener('click', () => action('Loading TV shows…', enterTV));
  $('movies').addEventListener('click', () => action('Loading movies…', enterMovies));
  $('refresh').addEventListener('click', () => state.section !== 'folders' ? syncLibrary() : browse(state.listing.breadcrumbs.at(-1).id));
  $('back').addEventListener('click', back);
  $('retry').addEventListener('click', () => state.retry?.());
  $('dismiss-error').addEventListener('click', () => { show('error', false); state.retry = null; });
  $('play').addEventListener('click', () => {
    const entry = state.selected;
    if (!entry?.video) return;
    action('Opening IINA…', async (signal, current) => {
      const data = await request(state.section !== 'folders' ? `${state.section}/play` : 'play', { id: entry.id }, signal);
      if (data?.ok !== true) throw new Error('Playback could not be confirmed.');
      if (current()) toast('Opened in IINA');
    }); // Never automatically repeat a playback request.
  });
  function setWatched(entry, quick = false) {
    if (!entry) return;
    const watched = !entry.watched;
    action('Updating watch status…', async (signal, current) => {
      const movie = state.section !== 'folders';
      const result = await request(movie ? `${state.section}/watched` : 'watched', { id: entry.id, watched }, signal);
      const data = movie ? catalog(result) : listing(result);
      if (!current()) return;
      if (!quick && !state.selected?.tvShow) state.selected = data.entries.find((item) => item.id === entry.id) || null;
      if (movie) renderCatalog(data); else renderListing(data);
      if (!quick) renderDetail();
      if (quick) {
        const card = [...$('entries').children].find(card => card.children[0].dataset.id === entry.id);
        (card?.children[1] || $('main')).focus();
      }
      toast(watched ? 'Marked as watched' : 'Marked as unwatched');
    });
  }
  $('mark').addEventListener('click', () => setWatched(state.selected));
  $('disconnect').addEventListener('click', () => {
    action('Disconnecting…', async (signal, current) => {
      const data = await request('disconnect', {}, signal);
      if (data?.ok !== true) throw new Error('Disconnection could not be confirmed.');
      if (!current()) return;
      state.catalog = null; state.section = 'folders'; state.connected = false; state.listing = null; state.selected = null; state.watched = 'all';
      renderAccount();
      $('password').value = ''; $('filter').value = ''; $('entries').replaceChildren(); $('breadcrumbs').replaceChildren();
      document.querySelectorAll('[data-watched]').forEach((item) => item.setAttribute('aria-pressed', String(item.dataset.watched === 'all')));
      screens(); $('main').focus(); toast('Disconnected');
    });
  });

  document.addEventListener('keydown', (event) => {
    if (identifying || event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || state.busy || !state.connected || event.target.closest('input, textarea, select, [contenteditable="true"]')) return;
    if (state.selected) {
      if (state.selected.tvShow && ['ArrowDown', 'ArrowUp', 'ArrowRight', 'ArrowLeft'].includes(event.key)) {
        const nodes = [...$('tv-episodes').querySelectorAll('summary, button')];
        const index = nodes.indexOf(document.activeElement);
        event.preventDefault();
        nodes[Math.max(0, Math.min(nodes.length - 1, index + (['ArrowDown', 'ArrowRight'].includes(event.key) ? 1 : -1)))]?.focus();
        return;
      }
      if (event.key === 'Escape' || event.key === 'Backspace') { event.preventDefault(); back(); }
      return;
    }
    if (event.key === 'Backspace') {
      event.preventDefault();
      goToParent();
      return;
    }
    const directions = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -1, ArrowDown: 1 };
    if (!(event.key in directions)) return;
    const nodes = [...$('entries').children].map(card => card.children[0]);
    if (!nodes.length) return;
    const index = nodes.findIndex(node => node === document.activeElement || (node.parentElement && node.parentElement === document.activeElement?.parentElement));
    if (index < 0 && event.target !== $('main') && !event.target.closest('#entries')) return;
    event.preventDefault();
    let step = directions[event.key];
    if (state.view === 'grid' && ['ArrowUp', 'ArrowDown'].includes(event.key)) {
      const cards = [...$('entries').children];
      const columns = cards.filter((card) => card.offsetTop === cards[0].offsetTop).length;
      step *= Math.max(1, columns);
    }
    nodes[index < 0 ? 0 : Math.max(0, Math.min(nodes.length - 1, index + step))].focus();
  });

  syncPreset();
  session();
})();
