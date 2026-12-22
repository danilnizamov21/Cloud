'use strict';
const $ = selector => document.querySelector(selector);
const endpoint = '/api/v1/admin/users';
let token = '';

function notice(text, error = false) {
  $('#notice').textContent = text;
  $('#notice').hidden = !text;
  $('#notice').classList.toggle('error', error);
}

async function members(user) {
  const headers = {'Content-Type':'application/json'};
  if (token) headers.Authorization = 'Bearer ' + token;
  const res = await fetch(endpoint, {method: user ? 'POST' : 'GET', headers, body:JSON.stringify(user)});
  if (!res.ok) {
    const errors = {
      400:'Проверьте имя, почту, роль и длину пароля.',
      401:'Войдите в медиатеку как администратор или укажите токен.',
      403:'Эта страница доступна только администратору.',
      409:'Эта почта уже зарегистрирована.'
    };
    if ([401,403].includes(res.status)) {
      $('#create').close();
      $('.memberTable').hidden = $('#addMember').hidden = true;
      $('tbody').replaceChildren();
      token = '';
    }
    throw new Error(errors[res.status] || 'Ошибка сервера.');
  }
  return res.json();
}

function renderUser(user) {
  const tr = document.createElement('tr');
  const values = [user.display_name, user.email, user.role === 'admin' ? 'Администратор' : 'Участник',
    new Date(user.created_at).toLocaleDateString('ru'),user.id];
  values.forEach((value,i) => {
    const td = tr.insertCell();
    if (i === 2) td.className = user.role;
    td.textContent = value;
  });
  return tr;
}

async function load() {
  try {
    const users = await members();
    $('tbody').replaceChildren(...users.map(renderUser));
    $('.memberTable').hidden = $('#addMember').hidden = $('#manual').open = false;
    notice('');
  } catch (err) {
    notice(err instanceof TypeError ? 'Нет связи с сервером.' : err.message,true);
  }
}

$('#access').onsubmit = e => {
  e.preventDefault();
  token = e.target.elements.token.value.trim().replace(/^Bearer\s+/i,'');
  e.target.reset();
  load();
};
$('#addMember').onclick = () => $('#create').showModal();
$('#cancel').onclick = () => $('#create').close();
$('#create').onclose = () => {
  $('#newMember').reset();
  $('.warning').textContent = '';
};
$('#newMember').onsubmit = async e => {
  e.preventDefault();
  const submit = $('#newMember [type=submit]');
  submit.disabled = true;
  try {
    const user = await members(Object.fromEntries(new FormData(e.target)));
    $('tbody').append(renderUser(user));
    $('#create').close();
    notice('Участник добавлен');
  } catch (err) {
    const text = err instanceof TypeError ? 'Нет связи с сервером.' : err.message;
    if ($('#create').open) $('.warning').textContent = text;
    else notice(text,true);
  } finally {
    submit.disabled = false;
  }
};
load();
