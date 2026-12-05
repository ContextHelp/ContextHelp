(function () {
  'use strict';
  var $ = function (id) { return document.getElementById(id); };
  var csrf = { 'X-Ctxt-CSRF': '1', 'Content-Type': 'application/json' };

  function api(method, path, body) {
    return fetch('/api/v1' + path, {
      method: method,
      credentials: 'same-origin',
      headers: method === 'GET' ? {} : csrf,
      body: body ? JSON.stringify(body) : undefined
    });
  }

  function text(tag, s, cls) {
    var e = document.createElement(tag);
    e.textContent = s;
    if (cls) { e.className = cls; }
    return e;
  }

  function loadSubs() {
    return api('GET', '/self/subscriptions').then(function (r) {
      var ul = $('subs');
      ul.textContent = '';
      if (!r.ok) { ul.appendChild(text('li', 'Not available on this instance.', 'dim')); return; }
      return r.json().then(function (j) {
        if (!j.topics.length) { ul.appendChild(text('li', 'None yet. If the publisher approves signups, they appear here.', 'dim')); }
        j.topics.forEach(function (t) {
          var li = text('li', t + ' ');
          var b = text('button', 'Leave');
          b.addEventListener('click', function () {
            api('DELETE', '/self/subscriptions/' + encodeURIComponent(t)).then(function () { loadSubs(); loadObjects(); });
          });
          li.appendChild(b);
          ul.appendChild(li);
        });
      });
    });
  }

  function loadObjects() {
    return api('GET', '/objects?limit=50').then(function (r) {
      var ul = $('objects');
      ul.textContent = '';
      if (!r.ok) { return; }
      return r.json().then(function (j) {
        var rows = j.data || [];
        if (!rows.length) { ul.appendChild(text('li', 'Nothing shared with you yet.', 'dim')); }
        rows.forEach(function (o) {
          var label = (o.title || (o.raw_content || '').slice(0, 120) || o.id);
          var li = text('li', label);
          var tags = (o.tags || []).map(function (t) { return t.label; }).join(', ');
          if (tags) { li.appendChild(text('span', '  ' + tags, 'dim')); }
          ul.appendChild(li);
        });
        $('more').textContent = j.total > rows.length ? 'Showing ' + rows.length + ' of ' + j.total + '. Pull the rest with a key.' : '';
      });
    });
  }

  $('mint').addEventListener('click', function () {
    api('POST', '/self/keys', { name: 'pull' }).then(function (r) {
      return r.json().then(function (j) {
        var k = $('key');
        k.hidden = false;
        k.textContent = r.ok ? j.key : 'Could not create a key.';
      });
    });
  });

  api('GET', '/whoami').then(function (r) {
    if (r.status === 401) {
      $('who').textContent = 'You are not signed in. Open the confirmation link from your email.';
      return;
    }
    return r.json().then(function (j) {
      $('who').textContent = 'Signed in as ' + (j.name || j.principal) + '.';
      return Promise.all([loadSubs(), loadObjects()]);
    });
  });
}());
