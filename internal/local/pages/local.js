(() => {
  const all = (s, r = document) => [...r.querySelectorAll(s)];
  document.addEventListener('submit', async e => {
    const b = e.submitter, f = e.target;
    if (b && b.dataset.confirm && !confirm(b.dataset.confirm)) return e.preventDefault();
    if (!('mark' in f.dataset) || !b) return;
    e.preventDefault();
    const d = new URLSearchParams(new FormData(f)); d.set(b.name, b.value);
    b.disabled = true;
    try {
      const r = await fetch(f.action, { method: 'POST', body: d, headers: { Accept: 'application/json' } }), a = await r.json();
      if (!r.ok) throw new Error(a.error);
      const li = f.closest('li'), on = b.value === '1';
      li.classList.toggle('off', !on); b.value = on ? '0' : '1'; b.textContent = on ? 'Cross out' : 'Take it';
      const n = document.getElementById('on'); if (n) n.textContent = a.on;
    } catch (x) { alert(x.message || 'The program does not answer. Is it still running?'); }
    b.disabled = false;
  });
  all('[data-submit]').forEach(x => x.onchange = () => x.form.requestSubmit());
  all('[data-back]').forEach(a => a.onclick = e => { if (history.length > 1) { e.preventDefault(); history.back(); } });
  all('[data-rows]').forEach(box => {
    const b = document.createElement('button'); b.type = 'button'; b.className = 'btn ghost small more'; b.textContent = 'One more';
    b.onclick = () => { const rows = [...box.children].filter(x => /row$/.test(x.className)), n = rows.at(-1).cloneNode(true); all('input', n).forEach(i => i.value = ''); all('select', n).forEach(i => i.selectedIndex = 0); rows.at(-1).after(n); n.querySelector('input').focus(); };
    box.append(b);
  });
  const t = document.querySelector('[data-task]'), bar = document.getElementById('bar');
  if (t && bar) {
    const look = async () => {
      try {
        const a = await (await fetch(t.dataset.task)).json();
        if (a.error) return location.reload();
        if (a.end) return location.replace(t.dataset.base + a.end);
        document.getElementById('what').textContent = a.what;
        if (a.all) { bar.max = a.all; bar.value = a.done; }
        document.getElementById('n').textContent = a.done ? a.done.toLocaleString('en') + (a.all ? ' of ' + a.all.toLocaleString('en') : ' files') : '';
      } catch { document.getElementById('what').textContent = 'The program does not answer. Is it still running?'; }
      setTimeout(look, 400);
    };
    look();
  }
  if (document.querySelector('[data-reload]')) setTimeout(() => location.reload(), 2500);
})();
