'use strict';

const $ = selector => document.querySelector(selector);
const api = '/api/v1/media';
const gallery = $('#gallery');
const viewer = $('#viewer');
const drop = $('#drop');
const choose = $('#choose');
const files = $('#files');
const query = $('#query');
const notice = $('#notice');
const sortBy = $('#sortBy');
const cards = new WeakMap();
let items = [];
let folders = [];
let current = null;
let trash = false;
let userID = '';
const editor = $('#editor');
const edit = $('#editForm');
const listFolders = $('#folders');
const folderURL = '/api/v1/folders';
let filter = '';
let limit = 0;
let busy = false;
const form = $('#accountForm');
const authError = $('#authError');
const submit = $('#submitAccount');
let registering = false;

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
  viewer.close();
  editor.close();
  folders = [];
  current = null;
  trash = false;
  userID = '';
  listFolders.replaceChildren();
  items = [];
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
  const scale = bytes >= 1048576 ? 2 : bytes >= 1024 ? 1 : 0;
  return (bytes / (1024 ** scale)).toLocaleString('ru', { maximumFractionDigits: 1 }) + ' ' + ['Б','КБ','МБ'][scale];
}

function count(n) {
  const form = new Intl.PluralRules('ru').select(n);
  return n + ' ' + ({ one:'файл', few:'файла', many:'файлов' })[form];
}

function message(text, error = false) {
  notice.hidden = !text;
  notice.classList.toggle('error', error);
  notice.textContent = text;
}

function mediaElement(item, full) {
  const video = item.type === 'video';
  const el = document.createElement(video ? 'video' : 'img');
  if (video) {
    el.controls = full;
    el.playsInline = true;
    el.preload = full ? 'metadata' : 'none';
  } else {
    el.alt = '';
    el.loading = full ? 'eager' : 'lazy';
  }
  el.addEventListener('error', () => {
    el.replaceWith(full ? 'Нет предпросмотра. Скачайте оригинал.' : 'Нет превью');
  });
  el.src = fileURL(item);
  return el;
}

function fileURL(item) {
  return api + '/' + encodeURIComponent(item.id) + (trash ? '?trash=1' : '');
}

function show(item) {
  $('#mediaActions').hidden = item.owner_id !== userID;
  $('#editMedia').hidden = trash;
  $('#trashMedia').textContent = trash ? 'Восстановить' : 'В корзину';
  $('#trashMedia').onclick = () => move(item, false);
  $('#editMedia').onclick = () => { viewer.close(); editResource(item, false); };
  $('#filename').textContent = item.name;
  $('#download').href = fileURL(item) + (trash ? '&download' : '?download');
  $('#details').textContent = size(item.size) + ' · ' + new Date(item.created).toLocaleString('ru');
  $('#preview').replaceChildren(mediaElement(item, true));
  viewer.showModal();
}
$('#closeViewer').onclick = () => viewer.close();
viewer.onclose = () => $('#preview').replaceChildren();
viewer.onclick = e => { if (e.target === viewer) viewer.close(); };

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
  button.title = item.name;
  button.append(thumb, title, meta);
  button.onclick = () => show(item);
  cards.set(item, button);
  return button;
}

function render() {
  const term = query.value.trim().toLowerCase();
  const folder = folders.find(f => f.id === current);
  if (!folder) current = null;
  const writable = !trash && (!folder || folder.owner_id === userID);
  $('#drop').hidden = $('#createFolder').hidden = !writable;
  $('#drop h1').textContent = folder ? 'Загрузка в «' + folder.name + '»' : 'Загрузите фото и видео';
  $('#up').hidden = !folder;
  $('#place').textContent = trash ? 'Корзина' : (folder?.name || '');
  $('#trash').textContent = trash ? 'К медиатеке' : 'Корзина';
  const folderIDs = new Set(folders.map(f=>f.id));
  const here = id => trash || (term && !current) || (folderIDs.has(id) ? id : null) === current;
  const visibleFolders = folders.filter(f => here(f.parent_id) && f.name.toLowerCase().includes(term));
  listFolders.replaceChildren(...visibleFolders.map(folderCard));
  const shown = items.filter(m => here(m.folder_id) && (!filter || filter === m.type) && m.name.toLowerCase().includes(term));
  if (sortBy.value === 'old') shown.reverse();
  if (sortBy.value === 'size') shown.sort((a,b) => b.size - a.size);
  if (sortBy.value === 'name') shown.sort((a,b) => a.name.localeCompare(b.name, 'ru', { numeric:true }));
  $('#count').textContent = count(shown.length);
  gallery.replaceChildren(...shown.map(card));
  $('#empty').hidden = shown.length + visibleFolders.length > 0;
  $('#empty h3').textContent = term || filter ? 'Ничего не найдено' : trash ? 'Корзина пуста' : current ? 'Папка пуста' : 'В медиатеке пока пусто';
  $('#empty p').textContent = term || filter ? 'Измените запрос или выберите другой фильтр.' : writable ? 'Здесь появятся ваши фото и видео' : '';
}

function select(type) {
  filter = type;
  for (const btn of document.querySelectorAll('[data-type]')) {
    btn.setAttribute('aria-pressed', btn.dataset.type === type);
  }
  render();
}
for (const btn of document.querySelectorAll('[data-type]')) btn.onclick = () => select(btn.dataset.type);
for (const btn of document.querySelectorAll('[data-view]')) {
  btn.onclick = () => {
    gallery.classList.toggle('list', btn.dataset.view === 'list');
    for (const other of document.querySelectorAll('[data-view]')) other.setAttribute('aria-pressed', other === btn);
  };
}
query.oninput = render;
sortBy.onchange = render;

async function refresh() {
  const suffix = trash ? '?trash=1' : '';
  const [res,dirs] = await Promise.all([fetch(api + suffix),fetch(folderURL + suffix)]);
  if (res.status === 401 || dirs.status === 401) return promptLogin();
  if (!res.ok || !dirs.ok) throw new Error('Медиатека недоступна.');
  const data = await res.json();
  folders = await dirs.json();
  userID = data.user_id;
  $('#adminLink').hidden = data.role !== 'admin';
  $('#auth').hidden = true;
  $('.account').hidden = $('main').hidden = false;
  items = data.items;
  limit = data.limit;
  $('#status').textContent = 'На связи';
  $('#status').classList.add('online');
  $('#user').textContent = data.display_name;
  $('#avatar').textContent = data.display_name.slice(0,1).toUpperCase();
  $('#limit').textContent = 'До ' + size(limit) + ' на файл';
  choose.disabled = false;
  render();
}

function send(file, label, parent) {
  return new Promise((resolve, reject) => {
    const body = new FormData();
    body.append('file', file);
    if (parent) body.append('folder_id', parent);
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
      const reason = {400:'Некорректный файл',403:'Нет права на загрузку в папку',404:'Папка не найдена',409:'Папка в корзине',413:'Превышен лимит запроса',415:'Нужны фото или видео'};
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
  $('#logout').disabled = true;
  choose.disabled = true;
  const errors = [];
  for (const [i, file] of batch.entries()) {
    const label = 'Загрузка ' + (i + 1) + ' из ' + batch.length + ' · ' + file.name;
    message(label);
    try {
      if (!file.size) throw new Error('Пустой файл');
      if (file.size >= limit) throw new Error('Файл слишком большой');
      await send(file, label, parent);
    } catch (e) {
      if (!$('#auth').hidden) {
        busy = false;
        $('#logout').disabled = false;
        message('');
        return;
      }
      errors.push(file.name + ' — ' + e.message);
    }
  }
  const done = batch.length - errors.length;
  if (done) {
    query.value = '';
    sortBy.value = 'new';
    select('');
    try {
      await refresh();
    } catch {
      errors.push('Не удалось обновить медиатеку. Перезагрузите страницу.');
    }
  }
  message(['Загружено ' + done + ' из ' + batch.length, ...errors].join('\n'), errors.length > 0);
  busy = false;
  $('#logout').disabled = false;
  choose.disabled = false;
}

choose.onclick = () => files.click();
files.onchange = () => {
  upload([...files.files]);
  files.value = '';
};
drop.ondragover = e => {
  e.preventDefault();
  if (!choose.disabled) drop.classList.add('over');
};
drop.ondragleave = e => { if (!drop.contains(e.relatedTarget)) drop.classList.remove('over'); };
drop.ondrop = e => {
  e.preventDefault();
  drop.classList.remove('over');
  upload([...e.dataTransfer.files]);
};

refresh().catch(() => promptLogin('Не удалось открыть медиатеку. Проверьте соединение.'));

function navigate(id) {
  current = id;
  query.value = '';
  message('');
  select('');
}

function folderCard(folder) {
  const row = document.createElement('div');
  const open = document.createElement('button');
  open.textContent = folder.name;
  open.title = folder.name;
  open.disabled = trash;
  open.onclick = () => navigate(folder.id);
  row.append(open);
  if (folder.owner_id === userID) {
    const settings = document.createElement('button');
    settings.textContent = trash ? 'Восстановить' : '•••';
    settings.setAttribute('aria-label', (trash ? 'Восстановить ' : 'Настроить ') + folder.name);
    settings.onclick = () => trash ? move(folder,true) : editResource(folder,true);
    row.append(settings);
  }
  return row;
}

$('#up').onclick = () => navigate(folders.find(f => f.id === current)?.parent_id || null);
$('#avatar').onclick = () => window.prompt('Ваш ID для доступа к файлам',userID);
$('#trash').onclick = async () => {
  if (busy) return;
  $('#trash').disabled = true;
  trash = !trash;
  try {
    await refresh();
    navigate(null);
  } catch {
    trash = !trash;
    message('Ошибка загрузки. Повторите попытку.',true);
  } finally {
    $('#trash').disabled = false;
  }
};

async function change(url, method, body) {
  const res = await fetch(url, {method,headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
  if (res.status === 401) {
    promptLogin('Войдите снова.');
    throw new Error('Войдите снова.');
  }
  if (!res.ok) {
    const reasons = {
      400:'Проверьте название и ID участников.',
      403:'Изменять объект может только владелец.',
      404:'Объект не найден.',
      409:'Сначала восстановите родительскую папку или обновите страницу.'
    };
    throw new Error(reasons[res.status] || 'Изменения не сохранены.');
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
edit.elements.visibility.onchange = () => {
  $('#idsField').hidden = edit.elements.visibility.value === 'all';
};

function editResource(item,isFolder) {
  const name = edit.elements.title;
  const visibility = edit.elements.visibility;
  const ids = edit.elements.ids;
  $('#editorTitle').textContent = !item ? 'Новая папка' : isFolder ? 'Настройки папки' : 'Доступ к файлу';
  $('#nameField').hidden = name.disabled = !isFolder;
  name.value = item?.name || '';
  visibility.value = item?.visibility || 'all';
  const initial = (item?.allowed_user_ids || []).join(', ');
  ids.value = initial;
  $('#hint').textContent = !isFolder && item.folder_id ?
    'Если оставить поле пустым, доступ получат участники из списка родительской папки.' :
    'Оставьте поле пустым для доступа только владельцу. Свой ID можно узнать по нажатию на аватар.';
  visibility.onchange();
  $('#remove').hidden = !item || !isFolder;
  $('#remove').textContent = 'В корзину';
  $('#remove').onclick = () => move(item,true);
  $('#editError').textContent = '';
  edit.onsubmit = async e => {
    e.preventDefault();
    $('#saveEdit').disabled = true;
    const sharing = {visibility:visibility.value, allowed_user_ids:ids.value.split(/[,\s]+/).filter(Boolean)};
    try {
      if (!item) {
        await change(folderURL,'POST',{name:name.value, parent_id:current, ...sharing});
        query.value = '';
      } else {
        const url = resourceURL(item,isFolder);
        if (item.visibility !== visibility.value || initial !== ids.value) {
          await change(url + '/visibility','PATCH',sharing);
        }
        if (isFolder && name.value !== item.name) await change(url,'PATCH',{name:name.value});
      }
      await refresh();
      editor.close();
      message('');
    } catch (err) {
      $('#editError').textContent = err.message;
    } finally {
      $('#saveEdit').disabled = false;
    }
  };
  editor.showModal();
}
