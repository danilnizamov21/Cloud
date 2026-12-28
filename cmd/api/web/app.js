'use strict';

const $ = selector => document.querySelector(selector);
const api = '/api/v1/media';
const gallery = $('#gallery');
const viewer = $('#viewer');
const drop = $('#drop');
const choose = $('#choose');
const files = $('#files');
const allFormats = files.accept;
const query = $('#query');
const notice = $('#notice');
const sortBy = $('#sortBy');
const library = $('.library');
const mediaFilters = $('#mediaFilters');
const mediaOrder = $('.mediaOrder');
const mediaOrderOptions = $('#mediaOrderOptions');
const cards = new WeakMap();
const folderTiles = new WeakMap();
let items = [];
let folders = [];
let current = null;
let section = 'home';
let homePhotos = new Map();
let homeFolderIDs = [];
let requestIndex = 0;
let page = null;
let trash = false;
let requestedTrash = false;
let userID = '';
const editor = $('#editor');
const edit = $('#editForm');
const listFolders = $('#folders');
const personalTrash = $('#trash');
const folderURL = '/api/v1/folders';
let filter = '';
let limit = 0;
let busy = false;
const form = $('#accountForm');
const authError = $('#authError');
const submit = $('#submitAccount');
let registering = false;

function usesMediaLayout(route = section) {
  return route === 'media' || route === 'folders' || route === 'personal';
}

function currentOrder() {
  return section === 'personal' ? sortBy.value : $('#mediaOrderOptions input:checked').value;
}

function switchMode(register) {
  registering = register;
  $('#loginMode').setAttribute('aria-pressed', !register);
  $('#registerMode').setAttribute('aria-pressed', register);
  for (const el of [form.elements.display_name, form.elements.invite_code]) {
    el.disabled = !register;
    el.parentElement.hidden = !register;
  }
  form.elements.password.autocomplete = register ? 'new-password' : 'current-password';
  form.elements.password.placeholder = register ? 'От 8 до 72 байт' : '';
  submit.textContent = register ? 'Создать аккаунт' : 'Войти';
  authError.hidden = true;
}

function promptLogin(error = '') {
  requestIndex++;
  resetSelection();
  setMediaFiltersOpen(false);
  viewer.close();
  editor.close();
  folders = [];
  homePhotos.clear();
  homeFolderIDs = [];
  $('#homePhotos').replaceChildren();
  $('#homeFolders').replaceChildren();
  $('#home').hidden = true;
  message('');
  current = null;
  page = null;
  trash = requestedTrash = false;
  filter = '';
  userID = '';
  listFolders.replaceChildren();
  items = [];
  displayed = [];
  gallery.replaceChildren();
  choose.disabled = true;
  $('main').hidden = $('.account').hidden = true;
  $('#auth').hidden = false;
  switchMode(false);
  authError.textContent = error;
  authError.hidden = !error;
}

$('#registerMode').onclick = () => switchMode(true);
$('#loginMode').onclick = () => switchMode(false);

form.onsubmit = async e => {
  e.preventDefault();
  submit.disabled = true;
  authError.hidden = true;
  try {
    const action = registering ? 'register' : 'login';
    const res = await fetch('/api/v1/auth/' + action, {
      method: 'POST',
      headers: {'Content-Type':'application/json', 'X-Family-Cloud':'web'},
      body: JSON.stringify(Object.fromEntries(new FormData(form)))
    });
    if (!res.ok) {
      const reasons = {
        400:'Проверьте имя, почту и пароль. Длина пароля от 8 до 72 байт.',
        401:'Неверная почта или пароль.',
        403:'Проверьте код приглашения.',
        409:'Эта почта уже зарегистрирована.'
      };
      throw new Error(reasons[res.status] || 'Не удалось войти. Попробуйте ещё раз.');
    }
    form.reset();
    await refresh();
  } catch (e) {
    authError.textContent = e instanceof TypeError ? 'Нет связи с сервером.' : e.message;
    authError.hidden = false;
  } finally {
    submit.disabled = false;
  }
};

$('#logout').onclick = async () => {
  try {
    const res = await fetch('/api/v1/auth/logout', {method:'POST'});
    if (!res.ok) throw new Error();
    location.reload();
  } catch {
    message('Не удалось выйти. Проверьте соединение и повторите попытку.', true);
  }
};

function size(bytes) {
  const scale = bytes >= 1073741824 ? 3 : bytes >= 1048576 ? 2 : bytes >= 1024 ? 1 : 0;
  return (bytes / (1024 ** scale)).toLocaleString('ru', { maximumFractionDigits: 1 }) + ' ' + ['Б','КБ','МБ','ГБ'][scale];
}

const plural = new Intl.PluralRules('ru');
function count(n, forms = {one:'файл', few:'файла', many:'файлов'}) {
  return n + ' ' + forms[plural.select(n)];
}

let noticeTimer;
function message(text, error = false) {
  clearTimeout(noticeTimer);
  notice.hidden = !text;
  notice.classList.toggle('error', error);
  notice.textContent = text;
  if (usesMediaLayout() && text && !error) {
    noticeTimer = setTimeout(() => { notice.hidden = true; }, 4500);
  }
}

function mediaElement(item, full) {
  const video = item.type === 'video';
  const el = document.createElement(video ? 'video' : 'img');
  if (video) {
    el.controls = full;
    el.playsInline = true;
    el.preload = full ? 'metadata' : 'none';
  } else {
    el.alt = full ? item.original_name : '';
    el.loading = full ? 'eager' : 'lazy';
  }
  const url = fileURL(item);
  const preview = !full && !video && (usesMediaLayout() || section === 'home');
  const previewURL = preview ? fileURL(item, true) : '';
  el.onerror = () => {
    if (preview && el.getAttribute('src') === previewURL) {
      el.src = url;
      return;
    }
    el.replaceWith(full ? 'Нет предпросмотра. Скачайте оригинал.' : 'Нет превью');
  };
  el.src = previewURL || url;
  return el;
}

function fileURL(item, preview = false) {
  return resourceURL(item, false) + (preview ? '/preview' : '') + (trash ? '?trash=1' : '');
}

const stage = $('#stage');
const fullscreen = $('#fullscreen');
const mediaBack = $('.mediaHeading a');
const dateFormat = new Intl.DateTimeFormat(undefined, {dateStyle:'medium', timeStyle:'short'});
const panelDate = new Intl.DateTimeFormat('ru-RU', {day:'2-digit', month:'2-digit', year:'numeric'});
let displayed = [];
let viewing = null;

function displayTime(selector, value) {
  const el = $(selector);
  el.dateTime = value;
  const date = new Date(value);
  el.title = dateFormat.format(date);
  el.textContent = usesMediaLayout() ? panelDate.format(date) : el.title;
}

function updateNavigation() {
  const i = displayed.findIndex(m => m.id === viewing);
  $('#previous').disabled = i <= 0;
  $('#next').disabled = i < 0 || i === displayed.length - 1;
  $('#position').textContent = (i+1) + ' / ' + displayed.length + (page?.more ? '+' : '');
  // Подгружаем соседнюю страницу, пока пользователь смотрит последние кадры.
  if (i >= displayed.length - 2 && page?.more && !page.error) loadFolderMedia(page);
}

function show(item) {
  viewing = item.id;
  const actions = $('#mediaActions');
  actions.replaceChildren();
  actions.hidden = !(item.can_delete && item.owner_id === userID);
  if (!actions.hidden) {
    if (!trash) {
      const access = document.createElement('button');
      access.id = 'editMedia';
      access.textContent = 'Доступ';
      access.onclick = () => editResource(item, false);
      actions.append(access);
    }
    const remove = document.createElement('button');
    remove.id = 'trashMedia';
    remove.textContent = trash ? 'Восстановить' : 'Удалить';
    if (!trash) remove.title = 'Переместить в корзину';
    remove.onclick = () => move(item, false);
    actions.append(remove);
  }
  $('#filename').textContent = item.original_name;
  $('#details').scrollTop = 0;
  $('#fileAuthor').textContent = item.owner_display_name;
  $('#fileSize').textContent = size(item.size);
  displayTime('#takenAt', item.taken_at);
  displayTime('#uploadedAt', item.created_at);
  $('#download').href = fileURL(item) + (trash ? '&download' : '?download');
  $('#preview').replaceChildren(mediaElement(item, true));
  fullscreen.hidden = item.type !== 'image' && !viewer.classList.contains('immersive');
  updateNavigation();
  if (viewer.open) return;
  if (usesMediaLayout()) {
    setMediaFiltersOpen(false);
    mediaBack.title = 'К списку медиа';
    viewer.show();
  } else {
    viewer.showModal();
  }
}

function step(direction) {
  const i = displayed.findIndex(m => m.id === viewing);
  if (i < 0) return;
  const item = displayed[i + direction];
  if (item) show(item);
}

function setImmersive(active) {
  viewer.classList.toggle('immersive',active);
  // При переходе на видео кнопка выхода должна оставаться доступной.
  fullscreen.hidden = !active && displayed.find(m => m.id === viewing)?.type !== 'image';
  fullscreen.setAttribute('aria-pressed',active);
  $('#fullscreen span').textContent = active ? 'Вернуться' : 'Открыть в полном экране';
  $('#fullscreen path').setAttribute('d',active ?
    'M10 4v6H4m16 0h-6V4M4 14h6v6m4 0v-6h6' :
    'M4 10V4h6m4 0h6v6m0 4v6h-6m-4 0H4v-6');
}

async function leaveFullscreen() {
  if (document.fullscreenElement === stage) {
    try {
      await document.exitFullscreen();
    } catch {
      if (document.fullscreenElement === stage) return;
    }
  }
  setImmersive(false);
}

fullscreen.onclick = async () => {
  if (viewer.classList.contains('immersive')) return leaveFullscreen();
  setImmersive(true);
  fullscreen.focus({preventScroll:true});
  // Встроенные браузеры могут запрещать Fullscreen API. CSS уже развернул диалог.
  try {
    await stage.requestFullscreen?.();
  } catch {
    return;
  }
  if (!viewer.open || !viewer.classList.contains('immersive')) await leaveFullscreen();
};
document.addEventListener('fullscreenchange', () => {
  if (!document.fullscreenElement) setImmersive(false);
});
$('#previous').onclick = () => step(-1);
$('#next').onclick = () => step(1);
let swipeStart = null;
stage.addEventListener('touchstart', e => {
  swipeStart = e.target instanceof HTMLImageElement &&
    e.touches.length === 1 ? e.touches[0] : null;
}, {passive:true});
stage.addEventListener('touchcancel', () => { swipeStart = null; });
stage.addEventListener('touchend', e => {
  const start = swipeStart;
  swipeStart = null;
  if (!start || e.touches.length) return;
  const dx = e.changedTouches[0].clientX - start.clientX;
  const dy = e.changedTouches[0].clientY - start.clientY;
  if (Math.abs(dx) >= 50 && Math.abs(dx) > Math.abs(dy) * 1.5) step(dx < 0 ? 1 : -1);
}, {passive:true});
$('#closeViewer').onclick = () => viewer.close();
mediaBack.onclick = e => {
  if (!viewer.open) return;
  e.preventDefault();
  viewer.close();
};
// На границе списка нажатая кнопка отключается и браузер переводит фокус на body.
document.addEventListener('keydown', e => {
  if (selectionMode && e.key === 'Escape' && !editor.open && mediaOrderOptions.hidden) {
    e.preventDefault();
    cancelSelection();
    return;
  }
  if (!viewer.open || editor.open || !mediaOrderOptions.hidden || e.altKey || e.ctrlKey || e.metaKey) return;
  if (e.key === 'Escape' && usesMediaLayout()) {
    e.preventDefault();
    if (viewer.classList.contains('immersive')) leaveFullscreen();
    else viewer.close();
    return;
  }
  if (e.target instanceof HTMLVideoElement) return;
  if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
    e.preventDefault();
    step(e.key === 'ArrowLeft' ? -1 : 1);
  }
});
viewer.oncancel = e => {
  if (viewer.classList.contains('immersive')) {
    e.preventDefault();
    leaveFullscreen();
  }
};
viewer.onclose = () => {
  if (viewer.open) return;
  mediaBack.title = current ? 'На уровень выше' : 'На главную';
  if (usesMediaLayout() && !editor.open) {
    const item = displayed.find(m => m.id === viewing);
    cards.get(item)?.focus({preventScroll:true});
  }
  viewing = null;
  leaveFullscreen();
  $('#preview').replaceChildren();
  $('#mediaActions').replaceChildren();
};
viewer.onclick = e => { if (e.target === viewer && !viewer.classList.contains('immersive')) viewer.close(); };

function card(item) {
  if (cards.has(item)) return cards.get(item);
  const button = document.createElement('button');
  const thumb = document.createElement('span');
  thumb.className = 'thumb ' + item.type;
  thumb.append(mediaElement(item, false));
  const title = document.createElement('strong');
  title.textContent = item.name;
  const meta = document.createElement('small');
  meta.textContent = size(item.size) + ' · ' + new Date(item.created).toLocaleDateString('ru');
  if (item.owner_display_name) {
    const author = document.createElement('span');
    author.className = 'author';
    author.textContent = item.owner_display_name;
    meta.prepend(author);
  }
  button.title = item.name;
  button.setAttribute('aria-label', item.original_name || item.name);
  button.append(thumb, title, meta);
  button.onclick = () => {
    if (!selectionMode) return show(item);
    if (item.type !== 'image') return;
    if (selectedPhotos.has(item.id)) selectedPhotos.delete(item.id);
    else selectedPhotos.add(item.id);
    button.setAttribute('aria-checked', selectedPhotos.has(item.id));
    updateSelectionBar();
  };
  cards.set(item, button);
  return button;
}

let selectionMode = false;
const selectedPhotos = new Set();
const selectPhotos = $('#selectPhotos');
const selectionBar = $('#selectionBar');
const selectionActions = $('#selectionActions');
let photoCount = 0;

function updateSelectionBar() {
  message('');
  const n = selectedPhotos.size;
  $('#selectionCount').textContent = 'Выбрано ' + n;
  $('#selectAll').textContent = n === photoCount ? 'Снять выбор' : 'Выбрать всё';
  selectionActions.hidden = !n;
}

function syncSelection() {
  const available = section === 'media' && !trash && displayed.some(m => m.type === 'image');
  selectPhotos.hidden = !available || selectionMode;
  selectionBar.hidden = !selectionMode;
  if (!selectionMode) return;
  photoCount = 0;
  for (const item of displayed) {
    const button = cards.get(item);
    if (item.type !== 'image') {
      button.disabled = true;
      continue;
    }
    photoCount++;
    // У всей карточки одна точка фокуса. Пробел и Enter работают как клик.
    button.setAttribute('role', 'checkbox');
    button.setAttribute('aria-checked', selectedPhotos.has(item.id));
  }
  updateSelectionBar();
}

function resetSelection() {
  if (!selectionMode) return;
  selectionMode = false;
  selectedPhotos.clear();
  for (const button of gallery.children) {
    button.disabled = false;
    button.removeAttribute('role');
    button.removeAttribute('aria-checked');
  }
  selectionActions.hidden = true;
  choose.disabled = busy || trash;
  syncSelection();
}

function cancelSelection() {
  message('');
  resetSelection();
  selectPhotos.focus({preventScroll:true});
}

function startSelection() {
  if (busy) return;
  selectionMode = true;
  choose.disabled = true;
  setMediaFiltersOpen(false);
  syncSelection();
  $('#selectAll').focus();
}
selectPhotos.onclick = startSelection;
$('#cancelSelection').onclick = cancelSelection;
$('#selectAll').onclick = () => {
  if (selectedPhotos.size === photoCount) selectedPhotos.clear();
  else for (const m of displayed) {
    if (m.type === 'image') selectedPhotos.add(m.id);
  }
  syncSelection();
};
$('#shareSelected').onclick = () => editSelection(false);
$('#trashSelected').onclick = () => editSelection(true);

// При переходе в другую папку или обновлении медиатеки старые ответы не применяются.
async function loadFolderMedia(state) {
  if (state.loading) return;
  state.loading = true;
  state.error = '';
  $('#more').disabled = true;
  $('#more').textContent = 'Загружаем…';
  $('#pageStatus').textContent = '';
  try {
    const batchSize = filter || currentOrder() !== 'new' ? 100 : 24;
    const url = resourceURL(state.folder, true) + '/media?limit=' + batchSize + '&offset=' + state.offset;
    const res = await fetch(url);
    if (page !== state) return;
    if (res.status === 401) return promptLogin('Войдите снова.');
    if (res.status === 404) {
      navigate(null);
      message('Папка больше недоступна.', true);
      return;
    }
    if (!res.ok) throw new Error();
    const data = await res.json();
    if (page !== state) return;
    for (const file of data.items) {
      // Общий список содержит настройки доступа, нужные автору при редактировании.
      state.files.set(file.id, {...state.metadata.get(file.id), ...file,
        folder_id:state.folder.id, owner_id:file.author.id});
    }
    state.offset += data.items.length;
    state.more = data.has_more;
  } catch {
    state.error = 'Не удалось получить содержимое папки.';
  } finally {
    state.loading = false;
    if (page === state) render();
  }
}

$('#more').onclick = () => loadFolderMedia(page);

function folderContents(folder, source) {
  if (page?.folder !== folder) {
    page = {folder, metadata:new Map(source.map(m => [m.id,m])), files:new Map(), offset:0, more:true};
  }
  // Фильтрация и сортировка должны учитывать всю папку.
  const needAll = filter || currentOrder() !== 'new';
  if (page.more && !page.error && (!page.offset || needAll)) loadFolderMedia(page);
  return [...page.files.values()];
}

// При обновлении данных сохраняем порядок доступных элементов и только
// заполняем освободившиеся места. Изменения прав берём из свежего ответа API.
function sample(rows, ids, count) {
  const available = new Map(rows.map(row => [row.id, row]));
  const kept = [];
  for (const id of ids) {
    if (available.has(id)) {
      kept.push(available.get(id));
      available.delete(id);
    }
  }
  const pool = [...available.values()];
  while (kept.length < count && pool.length) {
    const index = Math.floor(Math.random() * pool.length);
    kept.push(pool[index]);
    pool[index] = pool.at(-1);
    pool.pop();
  }
  return kept;
}

function homePhoto(item) {
  const button = document.createElement('button');
  button.setAttribute('aria-label', item.original_name);
  const img = mediaElement(item, false);
  img.loading = 'eager';
  button.append(img);
  return button;
}

function folderIcon(folder, cover) {
  const art = document.createElement('span');
  art.className = 'folderArt';
  if (cover) {
    const photo = document.createElement('img');
    photo.alt = '';
    photo.loading = 'lazy';
    photo.onerror = () => photo.remove();
    photo.src = fileURL(cover, true);
    art.append(photo);
  }
  const shared = folder && isShared(folder);
  if (shared || folder?.visibility === 'restricted') {
    const icon = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    const use = document.createElementNS(icon.namespaceURI, 'use');
    use.setAttribute('href', shared ? '#people' : '#lock');
    icon.setAttribute('role', 'img');
    icon.setAttribute('aria-label', shared ? 'Общая папка' : 'Ограниченный доступ');
    icon.append(use);
    art.append(icon);
  } else {
    art.setAttribute('aria-hidden', 'true');
  }
  return art;
}

$('.personalArt').prepend(folderIcon());
$('#empty').prepend(folderIcon());

function folderLink(folder, cover) {
  const link = document.createElement('a');
  link.href = '#folders/' + encodeURIComponent(folder.id);
  link.title = folder.name;
  const name = document.createElement('span');
  name.className = 'folderName';
  name.textContent = folder.name;
  link.append(folderIcon(folder, cover), name);
  return link;
}

function renderHome() {
  page = null;
  displayed = sample(items.filter(m => m.type === 'image' && !m.deleted_at), homePhotos.keys(), 5);
  const dirs = sample(folders.filter(f => !f.deleted_at), homeFolderIDs, 3);
  homePhotos = new Map(displayed.map(item => {
    const previous = homePhotos.get(item.id);
    const button = previous?.querySelector('img') ? previous : homePhoto(item);
    button.onclick = () => show(item);
    return [item.id, button];
  }));
  $('#homePhotos').replaceChildren(...homePhotos.values());
  homeFolderIDs = dirs.map(f => f.id);
  $('#homeFolders').replaceChildren(...dirs.map(folder => {
    const cover = items.find(m => m.folder_id === folder.id && m.type === 'image' && !m.deleted_at);
    return folderLink(folder, cover);
  }));
  $('.homeMedia .homeEmpty').hidden = displayed.length > 0;
  $('.homeDirs .homeEmpty').hidden = dirs.length > 0;
}

function updateHeading(folder) {
  const heading = $('.mediaHeading h1');
  heading.textContent = section === 'personal' ? 'Личное' : section === 'folders' ? 'Папки' : 'Медиа';
  if (folder) {
    const root = document.createElement('a');
    root.href = '#folders';
    root.textContent = 'Папки';
    const name = document.createElement('span');
    name.textContent = name.title = folder.name;
    heading.replaceChildren(root, name);
  }
  mediaBack.href = !folder ? '#home' : folder.parent_id ? '#folders/' + encodeURIComponent(folder.parent_id) : '#folders';
  if (!viewer.open) mediaBack.title = folder ? 'На уровень выше' : 'На главную';
}

function isShared(folder) {
  return folder.owner_id !== userID || folder.upload_policy !== 'owner';
}

function folderTile(folder, summary) {
  const cached = folderTiles.get(folder);
  if (cached && cached.cover === summary.cover && cached.files === summary.files && cached.dirs === summary.dirs) {
    return cached.tile;
  }
  const tile = document.createElement('div');
  const link = folderLink(folder, summary.cover);
  const meta = document.createElement('small');
  const details = [];
  if (summary.dirs) details.push(count(summary.dirs, {one:'папка', few:'папки', many:'папок'}));
  if (summary.files) details.push(count(summary.files));
  meta.textContent = details.join(' · ') || 'Пусто';
  link.append(meta);
  tile.append(link);
  if (folder.owner_id === userID) {
    const settings = document.createElement('button');
    settings.textContent = '•••';
    settings.title = 'Настройки папки';
    settings.setAttribute('aria-label', 'Настроить ' + folder.name);
    settings.onclick = () => editResource(folder, true);
    tile.append(settings);
  }
  folderTiles.set(folder, {tile, ...summary});
  return tile;
}

function renderFolderTiles(visible, files, directories) {
  // Для обложек и счётчиков используем только уже доступные пользователю объекты.
  const summaries = new Map(visible.map(f => [f.id, {dirs:0, files:0, size:0}]));
  for (const f of directories) {
    const parent = summaries.get(f.parent_id);
    if (parent) parent.dirs++;
  }
  for (const item of files) {
    const parent = summaries.get(item.folder_id);
    if (!parent) continue;
    parent.files++;
    parent.size += item.size;
    if (!parent.cover && item.type === 'image') parent.cover = item;
  }
  const order = currentOrder();
  if (order === 'name') visible.sort((a,b) => a.name.localeCompare(b.name, 'ru', {numeric:true}));
  else if (order === 'size') visible.sort((a,b) => summaries.get(b.id).size - summaries.get(a.id).size);
  else visible.sort((a,b) => (order === 'old' ? 1 : -1) * (Date.parse(a.created_at) - Date.parse(b.created_at)));
  listFolders.replaceChildren(...visible.map(f => folderTile(f, summaries.get(f.id))));
}

function render() {
  const home = section === 'home';
  const folderScreen = section === 'folders';
  const personal = section === 'personal';
  $('main').classList.toggle('mediaScreen', usesMediaLayout());
  $('main').classList.toggle('folderScreen', folderScreen);
  $('main').classList.toggle('personalScreen', personal);
  $('main').classList.toggle('trashTab', trash);
  $('#home').hidden = !home;
  $('main').hidden = home;
  if (home) {
    renderHome();
    return;
  }
  const onlyRestricted = personal && $('#restrictedOnly').checked;
  const mine = item => item.owner_id === userID && (!onlyRestricted || item.visibility === 'restricted');
  $('#privateFilter').hidden = !personal;
  mediaOrder.hidden = personal;
  const term = personal ? query.value.trim().toLowerCase() : '';
  const folder = folders.find(f => f.id === current);
  if (!folder) current = null;
  const shared = folder && folder.upload_policy !== 'owner';
  const owner = folder?.owner_id === userID;
  const folderList = folderScreen && !folder;
  updateHeading(folder);
  $('.mediaMenu nav').setAttribute('aria-label', folderList ? 'Разделы папок' : 'Разделы медиатеки');
  mediaOrderOptions.setAttribute('aria-label', folderList ? 'По дате создания' : 'По дате загрузки');
  const tabs = personal ? ['','image','video','folders'] :
    folderList ? ['','mine','shared','trash'] : ['','image','video','trash'];
  for (const btn of document.querySelectorAll('.mediaMenu [data-type]')) {
    const type = btn.dataset.type;
    btn.hidden = !tabs.includes(type);
    btn.setAttribute('aria-pressed', type === (trash ? 'trash' : filter));
  }
  $('#libraryTools').hidden = !personal;
  const writable = section === 'media' || folder?.can_upload;
  drop.hidden = !writable;
  $('#createFolder').hidden = section !== 'folders' || (!!folder && !owner);
  $('#manageFolder').hidden = trash || !owner;
  $('#manageFolder').onclick = () => editResource(folder, true);
  files.accept = shared ? '.jpg,.jpeg,.png,.webp,.heic,.mp4,.mov,.webm' : allFormats;
  $('#drop h1').textContent = folder ? 'Загрузка в «' + folder.name + '»' : 'Загрузите фото и видео';
  $('#drop p').textContent = shared ? 'Добавляйте фото и видео в формате JPEG, PNG, WebP, HEIC, MP4, MOV или WebM.' :
    'Перетащите файлы сюда или выберите их на устройстве';
  const personalFolders = personal && (!filter || filter === 'folders');
  const visibleFolders = folders.filter(f => {
    if (!f.name.toLowerCase().includes(term)) return false;
    if (personal) return personalFolders && mine(f);
    if (folderList && filter === 'mine') return f.owner_id === userID;
    if (folderList && filter === 'shared') return isShared(f);
    return trash || (folderScreen && !filter && f.parent_id === current);
  });
  let source = personal ? items.filter(mine) : items;
  listFolders.classList.toggle('folderGrid', folderScreen || personal);
  if (folderScreen || personalFolders) renderFolderTiles(visibleFolders, source, personal ? folders.filter(mine) : folders);
  else listFolders.replaceChildren(...visibleFolders.map(trashedFolderCard));
  if (personalFolders) listFolders.prepend(personalTrash);
  personalTrash.hidden = !personalFolders;
  if (folderList || filter === 'folders') source = [];
  else if (folder) source = items.filter(m => m.folder_id === current);
  if (folder) source = folderContents(folder, source);
  else page = null;
  const pending = page?.more;
  $('#pagination').hidden = !pending;
  if (pending && !page.loading) {
    $('#pageStatus').textContent = page.error;
    $('#more').disabled = false;
    $('#more').textContent = page.error ? 'Повторить' : 'Показать ещё';
  }
  const shown = source.filter(m => (!filter || filter === m.type) && m.name.toLowerCase().includes(term));
  const order = currentOrder();
  if (order === 'old') shown.reverse();
  if (order === 'size') shown.sort((a,b) => b.size - a.size);
  if (order === 'name') shown.sort((a,b) => a.name.localeCompare(b.name, 'ru', { numeric:true }));
  $('#personalMedia').hidden = !personal || !shown.length;
  $('#count').textContent = (pending ? 'Показано ' : '') + count(shown.length);
  displayed = shown;
  gallery.replaceChildren(...shown.map(card));
  syncSelection();
  if (viewer.open) {
    if (displayed.some(m => m.id === viewing)) updateNavigation();
    else viewer.close();
  }
  $('#empty').hidden = (section === 'media' && !trash) || pending || shown.length + visibleFolders.length > 0;
  if ($('#empty').hidden) return;
  if (folderScreen) {
    $('#empty h3').textContent = filter === 'shared' ? 'Общих папок пока нет' :
      filter === 'mine' ? 'У вас пока нет папок' : folderList ? 'Папок пока нет' :
      filter === 'video' ? 'В папке нет видео' : filter === 'image' ? 'В папке нет фото' : 'Папка пуста';
    $('#empty p').textContent = folderList ? (filter === 'shared' ? 'Здесь появятся папки для совместной загрузки и папки других участников.' :
      'Нажмите «Новая папка», чтобы создать первую папку.') : writable ? 'Добавьте фото или видео в эту папку.' : '';
    return;
  }
  $('#empty h3').textContent = trash ? 'Корзина пуста' : term ? 'Ничего не найдено' :
    filter === 'folders' ? 'Папок пока нет' : filter === 'image' ? 'Фото пока нет' :
    filter === 'video' ? 'Видео пока нет' : 'Нет личных файлов';
  $('#empty p').textContent = trash ? 'Здесь появятся удалённые фото, видео и папки.' :
    onlyRestricted ? 'Снимите фильтр «Закрытые».' : term ? 'Попробуйте другое название.' :
    filter ? 'Выберите «Все», чтобы увидеть остальные файлы.' : 'Здесь появятся ваши фото и видео.';
}

async function select(type) {
  if (type !== filter) resetSelection();
  if (usesMediaLayout()) viewer.close();
  if (section === 'folders' && type === 'trash') return openTrash();
  library.scrollTop = 0;
  // При быстром переключении новый запрос должен заменить ещё не завершённый.
  if (trash !== (type === 'trash') || requestedTrash !== trash) {
    message('');
    try {
      await refresh(type);
    } catch {
      message('Не удалось переключить вкладку. Попробуйте ещё раз.', true);
    }
    return;
  }
  if (trash) return;
  filter = type;
  render();
}
for (const btn of document.querySelectorAll('[data-type]')) btn.onclick = () => select(btn.dataset.type);
for (const btn of document.querySelectorAll('[data-view]')) {
  btn.onclick = () => {
    gallery.classList.toggle('list', btn.dataset.view === 'list');
    for (const other of document.querySelectorAll('[data-view]')) other.setAttribute('aria-pressed', other === btn);
  };
}
function setMediaFiltersOpen(open) {
  mediaFilters.setAttribute('aria-expanded', String(open));
  mediaOrderOptions.hidden = !open;
}
mediaFilters.onclick = () => setMediaFiltersOpen(mediaOrderOptions.hidden);
mediaOrderOptions.onchange = () => {
  viewer.close();
  library.scrollTop = 0;
  render();
};
mediaOrder.onkeydown = e => {
  if (e.key === 'Escape' && !mediaOrderOptions.hidden) {
    e.stopPropagation();
    setMediaFiltersOpen(false);
    mediaFilters.focus();
  }
};
mediaOrder.onfocusout = e => {
  if (e.relatedTarget && !mediaOrder.contains(e.relatedTarget)) setMediaFiltersOpen(false);
};
document.addEventListener('pointerdown', e => {
  if (!mediaOrderOptions.hidden && !mediaOrder.contains(e.target)) setMediaFiltersOpen(false);
});
query.oninput = render;
sortBy.onchange = render;

$('#restrictedOnly').onchange = () => {
  viewer.close();
  library.scrollTop = 0;
  render();
};

async function refresh(tab) {
  const request = ++requestIndex;
  const [route, folderID] = location.hash.slice(1).split('/');
  // Поддерживаем старые закладки на #trash.
  const target = route === 'trash' ? 'media' : ['media','personal','folders'].includes(route) ? route : 'home';
  const showTrash = route === 'trash' || (target === 'media' && (tab === undefined ? trash : tab === 'trash'));
  requestedTrash = showTrash;
  const suffix = showTrash ? '?trash=1' : '';
  const [res,dirs] = await Promise.all([fetch(api + suffix),fetch(folderURL + suffix)]);
  if (request !== requestIndex) return;
  if (res.status === 401 || dirs.status === 401) return promptLogin();
  if (!res.ok || !dirs.ok) throw new Error('Медиатека недоступна.');
  const [data, directory] = await Promise.all([res.json(), dirs.json()]);
  if (request !== requestIndex) return;
  if (route === 'trash') history.replaceState(null, '', '#media');
  resetSelection();
  const nextFolder = target === 'folders' && folderID ?
    directory.find(f => encodeURIComponent(f.id) === folderID)?.id || null : null;
  if (section !== target || current !== nextFolder) {
    if (usesMediaLayout(target) !== usesMediaLayout()) {
      (usesMediaLayout(target) ? $('main') : document.body).append(viewer);
    }
    setMediaFiltersOpen(false);
    library.scrollTop = 0;
    gallery.classList.toggle('list', target === 'personal' && $('[data-view="list"]').getAttribute('aria-pressed') === 'true');
  }
  section = target;
  trash = showTrash;
  filter = trash ? '' : (tab ?? filter);
  folders = directory;
  current = nextFolder;
  if (userID !== data.user_id) {
    homePhotos.clear();
    homeFolderIDs = [];
  }
  userID = data.user_id;
  $('#adminLink').hidden = data.role !== 'admin';
  $('#auth').hidden = true;
  $('.account').hidden = target !== 'personal';
  items = data.items;
  limit = data.limit;
  $('#status').textContent = 'На связи';
  $('#status').classList.add('online');
  $('#user').textContent = data.display_name;
  $('#user').title = data.display_name;
  $('#avatar').textContent = data.display_name.slice(0,1).toUpperCase();
  $('#limit').textContent = 'До ' + size(limit) + ' на файл';
  choose.disabled = busy || trash;
  render();
}

$('#reloadLibrary').onclick = async e => {
  const button = e.currentTarget;
  button.disabled = true;
  message('');
  try {
    await refresh();
  } catch {
    message('Не удалось обновить медиатеку.', true);
  } finally {
    button.disabled = false;
  }
};

function send(file, label, parent) {
  return new Promise((resolve, reject) => {
    const body = new FormData();
    if (parent) body.append('folder_id', parent);
    if (Number.isFinite(file.lastModified)) body.append('lastModified', String(file.lastModified));
    body.append('file', file);
    const xhr = new XMLHttpRequest();
    xhr.open('POST', api + '/upload');
    xhr.upload.onprogress = e => {
      if (e.lengthComputable) message(label + ' · ' + Math.round(100 * e.loaded / e.total) + '%');
    };
    xhr.onload = () => {
      if (xhr.status === 201) return resolve();
      if (xhr.status === 401) {
        promptLogin('Срок входа истёк. Войдите снова.');
        return reject(new Error('Требуется вход'));
      }
      const reason = {
        400:'Некорректный файл', 403:'У вас нет права загружать в эту папку',
        404:'Папка больше недоступна', 409:'Папка в корзине', 413:'Файл больше ' + size(limit),
        415:'Формат не поддерживается или расширение не соответствует содержимому'
      };
      reject(new Error(reason[xhr.status] || 'Ошибка сохранения'));
    };
    xhr.onerror = () => reject(new Error('Нет соединения с сервером'));
    xhr.send(body);
  });
}

async function upload(batch) {
  if (busy || choose.disabled || drop.hidden || !batch.length) return;
  const parent = current;
  busy = true;
  selectPhotos.disabled = true;
  $('#logout').disabled = true;
  choose.disabled = true;
  const errors = [];
  for (const [i, file] of batch.entries()) {
    const label = 'Загрузка ' + (i + 1) + ' из ' + batch.length + ' · ' + file.name;
    message(label);
    try {
      if (!file.size) throw new Error('Пустой файл');
      if (file.size > limit) throw new Error('Файл слишком большой');
      await send(file, label, parent);
    } catch (e) {
      if (!$('#auth').hidden) {
        busy = false;
        selectPhotos.disabled = false;
        $('#logout').disabled = false;
        message('');
        return;
      }
      errors.push(file.name + ' — ' + e.message);
    }
  }
  const done = batch.length - errors.length;
  if (done || parent) {
    if (done) {
      query.value = '';
      sortBy.value = 'new';
      filter = '';
    }
    try {
      await refresh();
    } catch {
      errors.push('Не удалось обновить медиатеку. Перезагрузите страницу.');
    }
  }
  message(['Загружено ' + done + ' из ' + batch.length, ...errors].join('\n'), errors.length > 0);
  busy = false;
  selectPhotos.disabled = false;
  $('#logout').disabled = false;
  choose.disabled = trash;
}

choose.onclick = () => files.click();
files.onchange = () => {
  upload([...files.files]);
  files.value = '';
};
$('main').ondragover = e => {
  if (drop.hidden || (!usesMediaLayout() && !drop.contains(e.target))) return;
  e.preventDefault();
  if (!choose.disabled) drop.classList.add('over');
};
$('main').ondragleave = e => {
  const zone = usesMediaLayout() ? e.currentTarget : drop;
  if (!zone.contains(e.relatedTarget)) drop.classList.remove('over');
};
$('main').ondrop = e => {
  e.preventDefault();
  drop.classList.remove('over');
  if (!usesMediaLayout() && !drop.contains(e.target)) return;
  upload([...e.dataTransfer.files]);
};

refresh().catch(() => promptLogin('Не удалось открыть медиатеку. Проверьте соединение.'));

function navigate(id) {
  location.hash = id ? 'folders/' + encodeURIComponent(id) : 'folders';
}

window.addEventListener('hashchange', () => openSection());
async function openSection(tab = '') {
  if (!userID) return;
  resetSelection();
  viewer.close();
  editor.close();
  page = null;
  message('');
  query.value = '';
  $('#restrictedOnly').checked = false;
  try {
    await refresh(tab);
    window.scrollTo(0,0);
  } catch {
    message('Не удалось открыть раздел. Обновите страницу.',true);
  }
}

function trashedFolderCard(folder) {
  const row = document.createElement('div');
  const open = document.createElement('button');
  const label = document.createElement('span');
  label.textContent = folder.name;
  label.className = 'folderName';
  open.append(folderIcon(), label);
  open.title = folder.name;
  open.disabled = true;
  row.append(open);
  if (folder.owner_id === userID) {
    const settings = document.createElement('button');
    settings.textContent = 'Восстановить';
    settings.setAttribute('aria-label', 'Восстановить ' + folder.name);
    settings.onclick = () => move(folder,true);
    row.append(settings);
  }
  return row;
}

$('#avatar').onclick = () => window.prompt('Ваш ID для доступа к файлам',userID);
personalTrash.onclick = openTrash;
$('#homeTrash').onclick = openTrash;
function openTrash() {
  if (busy) return;
  history.pushState(null, '', '#media');
  openSection('trash');
}

async function change(url, method, body) {
  const res = await fetch(url, {method,headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
  if (res.status === 401) {
    promptLogin('Войдите снова.');
    throw new Error('Войдите снова.');
  }
  if (!res.ok) {
    if (res.status === 400 && (await res.text()).trim() === 'uploader cannot view parent folder') {
      throw new Error('Сначала откройте выбранным участникам доступ к родительским папкам.');
    }
    if (res.status === 409 && method === 'DELETE' && url.startsWith(folderURL + '/')) {
      throw new Error('Внутри есть чужие файлы или папки. Только владельцы могут их убрать.');
    }
    const reasons = {
      400:'Проверьте настройки и выбранных участников.',
      403:'Изменять объект может только владелец.',
      404:'Объект не найден.',
      409:'Сначала восстановите родительскую папку или обновите страницу.'
    };
    const error = new Error(reasons[res.status] || 'Изменения не сохранены.');
    error.status = res.status;
    throw error;
  }
}

function resourceURL(item,isFolder) {
  return (isFolder ? folderURL : api) + '/' + encodeURIComponent(item.id);
}

async function move(item, isFolder) {
  if (!trash && !confirm('Переместить «' + item.name + '»' + (isFolder ? ' со всем содержимым' : '') + ' в корзину?')) return;
  try {
    await change(resourceURL(item,isFolder) + (trash ? '/restore' : ''), trash ? 'POST' : 'DELETE');
    viewer.close();
    editor.close();
    if (isFolder && current === item.id) {
      history.replaceState(null, '', mediaBack.hash);
      filter = '';
    }
    await refresh();
    message(trash ? 'Восстановлено' : 'Перемещено в корзину');
  } catch (e) {
    if (editor.open) $('#editError').textContent = e.message;
    else {
      viewer.close();
      message(e.message,true);
    }
  }
}

$('#createFolder').onclick = () => editResource(null,true);
$('#cancelEdit').onclick = () => editor.close();

async function loadMembers() {
  const res = await fetch('/api/v1/users');
  if (res.status === 401) promptLogin('Войдите снова.');
  if (!res.ok) throw new Error('Не удалось загрузить список участников.');
  return (await res.json()).filter(u => u.id !== userID)
    .sort((a,b) => a.display_name.localeCompare(b.display_name, 'ru'));
}

// Списки просмотра и загрузки используют один справочник, но независимый выбор.
function memberPicker(picker, initial, getMembers) {
  const selected = new Set(initial);
  picker.open = false;
  picker.replaceChildren($('#memberPicker').content.cloneNode(true));
  const selection = picker.querySelector('summary');
  const search = picker.querySelector('input');
  const choices = picker.querySelector('[role=group]');
  const status = picker.querySelector('[role=status]');
  choices.setAttribute('aria-label', picker.getAttribute('aria-label'));
  let users;
  let loading = false;

  function summary() {
    const names = (users || []).filter(u => selected.has(u.id)).map(u => u.display_name);
    selection.textContent = names.length ? names.join(', ') : 'Выбрать участников';
  }
  function draw() {
    const term = search.value.trim().toLocaleLowerCase('ru');
    choices.replaceChildren();
    for (const user of users || []) {
      if (!user.display_name.toLocaleLowerCase('ru').includes(term)) continue;
      const label = document.createElement('label');
      const check = document.createElement('input');
      check.type = 'checkbox';
      check.checked = selected.has(user.id);
      check.onchange = () => {
        if (check.checked) selected.add(user.id);
        else selected.delete(user.id);
        summary();
      };
      const name = document.createElement('span');
      name.textContent = user.display_name;
      label.append(check, name);
      choices.append(label);
    }
    status.textContent = choices.childElementCount ? '' : term ? 'Никого не нашли' : 'Других участников пока нет';
    summary();
  }
  async function load() {
    if (users || loading) return;
    loading = true;
    search.disabled = true;
    status.textContent = 'Загружаем список…';
    try {
      users = await getMembers();
      search.disabled = false;
      draw();
    } catch {
      status.textContent = 'Не удалось загрузить список. Закройте и откройте его снова.';
    } finally {
      loading = false;
    }
  }
  search.oninput = draw;
  search.onkeydown = e => { if (e.key === 'Enter') e.preventDefault(); };
  picker.ontoggle = () => { if (picker.open) load(); };
  summary();
  return {load, ids: () => [...selected].sort()};
}

function prepareEditor(item, isFolder, group = null) {
  const name = edit.elements.title;
  const visibility = edit.elements.visibility;
  const policy = edit.elements.upload_policy;
  let members;
  function getMembers() {
    return members ??= loadMembers().catch(err => {
      members = null;
      throw err;
    });
  }
  const viewers = memberPicker($('#viewerPicker'), item?.allowed_user_ids, getMembers);
  const uploaders = memberPicker($('#uploaderPicker'), item?.upload_user_ids, getMembers);
  $('#groupSummary').hidden = !group;
  $('#modeField').hidden = visibility.disabled = !!group?.remove;
  $('#saveEdit').textContent = group?.remove ? 'В корзину' : group ? 'Применить' : 'Сохранить';
  $('#editorTitle').textContent = group ? (group.remove ? 'Переместить в корзину?' : 'Доступ к фотографиям') :
    !item ? 'Новая папка' : isFolder ? 'Настройки папки' : 'Доступ к файлу';
  $('#nameField').hidden = name.disabled = !isFolder;
  name.value = item?.name || '';
  $('#policyField').hidden = policy.disabled = !isFolder;
  policy.value = item?.upload_policy || 'owner';
  policy.onchange = () => {
    $('#uploaderPicker').hidden = policy.value !== 'selected';
    $('#policyHint').textContent = {
      owner:'Добавлять файлы можете только вы.',
      members:'Добавлять фото и видео смогут все, кто видит папку.',
      selected:'Выбранные смогут смотреть и добавлять файлы. При удалении из списка просмотр сохранится. Если список пуст, загружать можете только вы.'
    }[policy.value];
    if (policy.value === 'selected') uploaders.load();
  };
  policy.onchange();
  visibility.value = group ? '' : item?.visibility || 'all';
  const nested = isFolder ? (item ? item.parent_id : current) : item?.folder_id;
  visibility.querySelector('[value=all]').textContent = group?.inFolder ? 'Всем с учётом доступа к папкам' :
    !nested ? 'Всем в семье' : isFolder ? 'Всем, кто видит родительскую папку' : 'Всем, кто видит папку';
  $('#hint').textContent = isFolder ?
    'Участники, которым вы разрешите загрузку, также получат доступ к просмотру.' :
    group?.inFolder ? 'Участникам нужен доступ к папкам. Без выбора действуют списки папок, а фото вне папок видите только вы.' :
    nested ? 'Для просмотра нужен доступ к папке. Если никого не выбрать, действует список участников папки.' :
    'Если никого не выбрать, доступ будет только у вас.';
  visibility.onchange = () => {
    $('#viewField').hidden = visibility.value !== 'restricted';
    if (visibility.value === 'restricted') viewers.load();
  };
  visibility.onchange();
  $('#remove').hidden = !item || !isFolder;
  $('#remove').textContent = 'В корзину';
  $('#remove').onclick = () => move(item,true);
  $('#editError').textContent = '';
  const sharing = () => ({visibility:visibility.value, allowed_user_ids:visibility.value === 'restricted' ? viewers.ids() : []});
  return {sharing, uploaders};
}

function editResource(item,isFolder) {
  const {sharing:readSharing, uploaders} = prepareEditor(item, isFolder);
  const name = edit.elements.title;
  const policy = edit.elements.upload_policy;
  edit.onsubmit = async e => {
    e.preventDefault();
    $('#saveEdit').disabled = true;
    $('#editError').textContent = '';
    let changed = false;
    const nextPolicy = policy.value;
    const uploadIDs = nextPolicy === 'selected' ? uploaders.ids() : [];
    const upload = {upload_policy:nextPolicy, upload_user_ids:uploadIDs};
    const sharing = readSharing();
    try {
      if (!item) {
        await change(folderURL,'POST',{name:name.value, parent_id:current, ...upload, ...sharing});
        query.value = '';
        filter = '';
      } else {
        const url = resourceURL(item,isFolder);
        const changePolicy = isFolder && (item.upload_policy !== nextPolicy ||
          JSON.stringify(item.upload_user_ids || []) !== JSON.stringify(uploadIDs));
        const savePolicy = async (settings = upload) => {
          await change(url + '/upload-policy','PATCH',settings);
          Object.assign(item, settings);
          changed = true;
        };
        // Сначала ограничиваем загрузку, расширяем её только после обновления доступа.
        const changeAccess = item.visibility !== sharing.visibility ||
          JSON.stringify([...(item.allowed_user_ids || [])].sort()) !== JSON.stringify(sharing.allowed_user_ids);
        if (changeAccess && item.upload_policy === 'selected' && nextPolicy === 'members' && sharing.visibility === 'restricted') {
          // Старый список загрузки иначе автоматически получит просмотр при изменении доступа.
          await savePolicy({upload_policy:'owner', upload_user_ids:[]});
        }
        if (changePolicy && nextPolicy !== 'members') await savePolicy();
        if (changeAccess) {
          await change(url + '/visibility','PATCH',sharing);
          Object.assign(item, sharing);
          changed = true;
        }
        if (changePolicy && nextPolicy === 'members') await savePolicy();
        if (isFolder && name.value !== item.name) await change(url,'PATCH',{name:name.value});
      }
      // Повторная загрузка страниц папки закрывает открытый снимок.
      // Для файла права уже обновлены, меняется только фильтр в «Личном».
      if (isFolder) await refresh();
      else if (section === 'personal') render();
      editor.close();
      message('');
    } catch (err) {
      if (changed) render();
      $('#editError').textContent = (changed ? 'Часть настроек уже сохранена. ' : '') + err.message;
    } finally {
      $('#saveEdit').disabled = false;
    }
  };
  editor.showModal();
}

function editSelection(remove) {
  const own = displayed.filter(m => m.type === 'image' && selectedPhotos.has(m.id) && m.owner_id === userID);
  const skipped = selectedPhotos.size - own.length;
  if (!own.length) {
    message('Выбраны только чужие фото. Изменять их может только владелец.');
    return;
  }
  const {sharing} = prepareEditor(null, false, {remove, inFolder:own.some(m => m.folder_id)});
  const summary = $('#groupSummary');
  summary.textContent = (remove ? 'Выбрано ' + own.length + ' ваших фото.' :
    'Новые настройки заменят прежние для ' + own.length + ' фото.') +
    (skipped ? ' Чужие фото (' + skipped + ') останутся без изменений.' : '');
  edit.onsubmit = async e => {
    e.preventDefault();
    if (edit.inert) return;
    const settings = remove ? undefined : sharing();
    edit.inert = true;
    editor.oncancel = event => event.preventDefault();
    const failed = new Set();
    let forbidden = 0;
    try {
      for (const [i, item] of own.entries()) {
        if (!selectionMode || item.owner_id !== userID) return;
        summary.textContent = 'Обработка ' + (i + 1) + ' из ' + own.length;
        const url = resourceURL(item, false);
        try {
          if (remove) await change(url, 'DELETE');
          else await change(url + '/visibility', 'PATCH', settings);
          if (remove) homePhotos.delete(item.id);
        } catch (err) {
          if (!userID) return;
          failed.add(item.id);
          if (err.status === 403) forbidden++;
        }
      }
      if (!selectionMode) return;
      const report = [(remove ? 'Перемещено в корзину — ' : 'Доступ изменён — ') + (own.length - failed.size)];
      if (skipped) report.push('пропущено чужих — ' + skipped);
      if (forbidden) report.push('нет прав (403) — ' + forbidden);
      if (failed.size > forbidden) report.push('ошибок — ' + (failed.size - forbidden));
      resetSelection();
      try {
        await refresh();
      } catch {
        report.push('не удалось обновить список');
      }
      if (!editor.open || section !== 'media' || trash) return;
      editor.close();
      // После частичной ошибки оставляем выбранными только доступные для повтора фото.
      for (const m of displayed) {
        if (failed.has(m.id) && m.owner_id === userID) selectedPhotos.add(m.id);
      }
      if (selectedPhotos.size) startSelection();
      message(report.join(' · '));
      if (!selectPhotos.hidden) selectPhotos.focus({preventScroll:true});
    } finally {
      edit.inert = false;
      editor.oncancel = null;
    }
  };
  editor.showModal();
  if (remove) $('#cancelEdit').focus();
}
