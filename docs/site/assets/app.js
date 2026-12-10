// k12r docs: language, navigation, search, theme and code blocks. No dependencies.
(() => {
  'use strict'

  const UI = {
    en: {
      title: 'k12r documentation',
      search: 'Search the docs',
      onThisPage: 'On this page',
      none: 'No results for',
      copy: 'Copy',
      copied: 'Copied',
      menu: 'Menu',
      theme: 'Toggle theme',
      nav: 'Documentation',
      skip: 'Skip to content',
    },
    'pt-BR': {
      title: 'Documentação do k12r',
      search: 'Buscar na documentação',
      onThisPage: 'Nesta página',
      none: 'Nada encontrado para',
      copy: 'Copiar',
      copied: 'Copiado',
      menu: 'Menu',
      theme: 'Alternar tema',
      nav: 'Documentação',
      skip: 'Ir para o conteúdo',
    },
  }

  const root = document.documentElement
  const store = (k, v) => {
    try {
      localStorage.setItem(k, v)
    } catch {
      /* storage unavailable: the choice just does not persist */
    }
  }
  const $ = (sel, el = document) => el.querySelector(sel)
  const $$ = (sel, el = document) => [...el.querySelectorAll(sel)]
  const lang = () => root.dataset.lang
  const t = (k) => UI[lang()][k]
  const activeDoc = () => $(`.doc[data-doc="${lang()}"]`)
  const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c])

  /* ---------- ids: only the active translation owns them ---------- */
  function syncIds() {
    for (const doc of $$('.doc')) {
      const own = doc.dataset.doc === lang()
      for (const el of $$('[data-id]', doc)) {
        if (own) el.id = el.dataset.id
        else el.removeAttribute('id')
      }
    }
  }

  /* ---------- code blocks ---------- */
  function highlight(text, kind) {
    if (kind !== 'bash' && kind !== 'yaml') return esc(text)
    return text
      .split('\n')
      .map((line) => {
        const m = line.match(/^(\s*)#(.*)$/)
        if (m) return `${m[1]}<span class="tk-c">#${esc(m[2])}</span>`
        let out = ''
        let rest = line
        let comment = ''
        const trail = rest.match(/\s#\s.*$/)
        if (trail && kind === 'bash' && !/['"][^'"]*#/.test(rest)) {
          comment = trail[0]
          rest = rest.slice(0, rest.length - comment.length)
        }
        out = esc(rest)
          .replace(/(&#39;|'[^']*'|&quot;[^&]*?&quot;)/g, (s) => `<span class="tk-s">${s}</span>`)
          .replace(/(^|\s)(--?[a-zA-Z][\w-]*)/g, '$1<span class="tk-f">$2</span>')
        return out + (comment ? `<span class="tk-c">${esc(comment)}</span>` : '')
      })
      .join('\n')
  }

  function enhanceCode() {
    for (const pre of $$('.doc pre')) {
      const code = $('code', pre) || pre
      const raw = code.textContent.replace(/\n$/, '')
      code.innerHTML = highlight(raw, pre.dataset.lang)
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = 'copy'
      btn.addEventListener('click', async () => {
        try {
          await navigator.clipboard.writeText(raw)
        } catch {
          const ta = document.createElement('textarea')
          ta.value = raw
          document.body.append(ta)
          ta.select()
          document.execCommand('copy')
          ta.remove()
        }
        btn.textContent = t('copied')
        btn.classList.add('done')
        setTimeout(() => {
          btn.textContent = t('copy')
          btn.classList.remove('done')
        }, 1500)
      })
      pre.append(btn)
    }
    for (const table of $$('.doc table')) {
      const wrap = document.createElement('div')
      wrap.className = 'table-wrap'
      table.replaceWith(wrap)
      wrap.append(table)
    }
    for (const h of $$('.doc h3[data-id]')) {
      const a = document.createElement('a')
      a.className = 'anchor'
      a.href = `#${h.dataset.id}`
      a.setAttribute('aria-label', 'Link')
      a.textContent = '#'
      h.append(a)
    }
  }
  function labelCopyButtons() {
    for (const b of $$('.copy')) if (!b.classList.contains('done')) b.textContent = t('copy')
  }

  /* ---------- navigation and table of contents ---------- */
  let spyItems = []

  function chapters() {
    return $$('section.chapter', activeDoc())
  }

  function buildNav() {
    const groups = []
    for (const ch of chapters()) {
      const name = ch.dataset.group
      let g = groups.find((x) => x.name === name)
      if (!g) groups.push((g = { name, items: [] }))
      g.items.push(ch)
    }
    const nav = $('#sidebar')
    nav.setAttribute('aria-label', t('nav'))
    nav.innerHTML = groups
      .map(
        (g) =>
          `<div class="nav-group"><h2>${esc(g.name)}</h2><ul>${g.items
            .map((c) => `<li><a href="#${c.dataset.id}" data-nav="${c.dataset.id}">${esc(c.dataset.title)}</a></li>`)
            .join('')}</ul></div>`,
      )
      .join('')
  }

  function buildSpy() {
    spyItems = []
    for (const ch of chapters()) {
      spyItems.push({ el: ch, id: ch.dataset.id, chapter: ch.dataset.id, h3: false })
      for (const h of $$('h3[data-id]', ch)) spyItems.push({ el: h, id: h.dataset.id, chapter: ch.dataset.id, h3: true })
    }
  }

  let currentChapter = null
  function renderToc(chapterId) {
    const toc = $('#toc')
    const ch = chapters().find((c) => c.dataset.id === chapterId)
    const hs = ch ? $$('h3[data-id]', ch) : []
    toc.setAttribute('aria-label', t('onThisPage'))
    toc.innerHTML = hs.length
      ? `<h2>${esc(t('onThisPage'))}</h2><ul>${hs
          .map((h) => `<li><a href="#${h.dataset.id}" data-toc="${h.dataset.id}">${esc(h.firstChild.textContent.trim())}</a></li>`)
          .join('')}</ul>`
      : ''
  }

  function spy() {
    if (!spyItems.length) return
    const line = window.scrollY + 56 + 90
    let cur = spyItems[0]
    for (const it of spyItems) {
      if (it.el.getBoundingClientRect().top + window.scrollY <= line) cur = it
      else break
    }
    // At the very bottom the last chapter wins even if it is short.
    if (window.innerHeight + window.scrollY >= document.body.scrollHeight - 4) cur = spyItems[spyItems.length - 1]
    if (cur.chapter !== currentChapter) {
      currentChapter = cur.chapter
      renderToc(currentChapter)
      for (const a of $$('[data-nav]')) {
        const on = a.dataset.nav === currentChapter
        if (on) a.setAttribute('aria-current', 'true')
        else a.removeAttribute('aria-current')
        if (on) a.scrollIntoView({ block: 'nearest' })
      }
    }
    for (const a of $$('[data-toc]')) {
      if (cur.h3 && a.dataset.toc === cur.id) a.setAttribute('aria-current', 'true')
      else a.removeAttribute('aria-current')
    }
  }

  let ticking = false
  addEventListener(
    'scroll',
    () => {
      if (ticking) return
      ticking = true
      requestAnimationFrame(() => {
        ticking = false
        spy()
      })
    },
    { passive: true },
  )

  /* ---------- language ---------- */
  function currentAnchor() {
    if (!spyItems.length) return null
    const line = window.scrollY + 56 + 90
    let cur = spyItems[0]
    for (const it of spyItems) {
      if (it.el.getBoundingClientRect().top + window.scrollY <= line) cur = it
      else break
    }
    return cur.id
  }

  function applyLang(next, keepPlace) {
    const place = keepPlace ? currentAnchor() : null
    root.dataset.lang = next
    root.lang = next
    store('k12r-docs-lang', next)
    const url = new URL(location.href)
    url.searchParams.set('lang', next)
    history.replaceState(null, '', url)
    syncIds()
    buildNav()
    buildSpy()
    currentChapter = null
    document.title = t('title')
    $('[data-ui="search"]').textContent = t('search')
    $('#search-input').placeholder = t('search')
    $('#theme').setAttribute('aria-label', t('theme'))
    $('#menu').setAttribute('aria-label', t('menu'))
    $('.skip').textContent = t('skip')
    for (const b of $$('[data-set-lang]')) b.setAttribute('aria-pressed', String(b.dataset.setLang === next))
    labelCopyButtons()
    searchIndex = null
    const target = place || location.hash.slice(1)
    const el = target && document.getElementById(target)
    if (el) {
      root.style.scrollBehavior = 'auto'
      el.scrollIntoView()
      root.style.scrollBehavior = ''
    }
    spy()
  }

  for (const b of $$('[data-set-lang]')) b.addEventListener('click', () => applyLang(b.dataset.setLang, true))

  /* ---------- theme ---------- */
  $('#theme').addEventListener('click', () => {
    const next = root.dataset.theme === 'dark' ? 'light' : 'dark'
    root.dataset.theme = next
    store('k12r-docs-theme', next)
  })

  /* ---------- mobile sidebar ---------- */
  const sidebar = $('#sidebar')
  const scrim = $('#scrim')
  function setMenu(open) {
    sidebar.classList.toggle('open', open)
    scrim.hidden = !open
    $('#menu').setAttribute('aria-expanded', String(open))
  }
  $('#menu').addEventListener('click', () => setMenu(!sidebar.classList.contains('open')))
  scrim.addEventListener('click', () => setMenu(false))
  sidebar.addEventListener('click', (e) => {
    if (e.target.closest('a')) setMenu(false)
  })

  /* ---------- search ---------- */
  let searchIndex = null
  const dialog = $('#search-dialog')
  const input = $('#search-input')
  const list = $('#search-results')
  let active = 0
  let shown = []

  function buildIndex() {
    const out = []
    for (const ch of chapters()) {
      let entry = { id: ch.dataset.id, title: ch.dataset.title, group: ch.dataset.group, text: '' }
      out.push(entry)
      for (const node of ch.children) {
        if (node.tagName === 'H3') {
          entry = { id: node.dataset.id, title: node.firstChild.textContent.trim(), group: ch.dataset.title, text: '' }
          out.push(entry)
        } else {
          entry.text += ' ' + node.textContent.replace(/\s+/g, ' ')
        }
      }
    }
    return out.map((e) => ({ ...e, hay: (e.title + ' ' + e.text).toLowerCase(), tl: e.title.toLowerCase() }))
  }

  function snippet(text, tokens) {
    const low = text.toLowerCase()
    let at = -1
    for (const tk of tokens) {
      const i = low.indexOf(tk)
      if (i >= 0 && (at < 0 || i < at)) at = i
    }
    if (at < 0) return text.trim().slice(0, 110)
    const from = Math.max(0, at - 30)
    return (from ? '…' : '') + text.slice(from, from + 120).trim()
  }

  function mark(s, tokens) {
    let h = esc(s)
    for (const tk of tokens) h = h.replace(new RegExp(`(${tk.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')})`, 'ig'), '<mark>$1</mark>')
    return h
  }

  function runSearch() {
    searchIndex ||= buildIndex()
    const q = input.value.trim().toLowerCase()
    if (!q) {
      list.innerHTML = ''
      shown = []
      return
    }
    const tokens = q.split(/\s+/).filter(Boolean)
    shown = searchIndex
      .map((e) => {
        if (!tokens.every((tk) => e.hay.includes(tk))) return null
        const score = tokens.reduce((n, tk) => n + (e.tl.includes(tk) ? 10 : 0) + (e.tl.startsWith(tk) ? 5 : 0), 0)
        return { e, score }
      })
      .filter(Boolean)
      .sort((a, b) => b.score - a.score)
      .slice(0, 8)
      .map((x) => x.e)
    active = 0
    list.innerHTML = shown.length
      ? shown
          .map(
            (e, i) =>
              `<li><a href="#${e.id}" role="option" data-i="${i}" aria-selected="${i === 0}"><span class="r-path">${esc(e.group)}</span><span class="r-title">${mark(e.title, tokens)}</span><span class="r-snip">${mark(snippet(e.text, tokens), tokens)}</span></a></li>`,
          )
          .join('')
      : `<li class="empty">${esc(t('none'))} “${esc(input.value.trim())}”</li>`
  }

  function select(i) {
    const items = $$('a[data-i]', list)
    if (!items.length) return
    active = (i + items.length) % items.length
    items.forEach((a, n) => a.setAttribute('aria-selected', String(n === active)))
    items[active].scrollIntoView({ block: 'nearest' })
  }

  function openSearch() {
    dialog.hidden = false
    input.value = ''
    list.innerHTML = ''
    input.focus()
  }
  function closeSearch() {
    dialog.hidden = true
  }
  $('#search-open').addEventListener('click', openSearch)
  dialog.addEventListener('mousedown', (e) => {
    if (e.target === dialog) closeSearch()
  })
  input.addEventListener('input', runSearch)
  list.addEventListener('click', (e) => {
    if (e.target.closest('a')) closeSearch()
  })
  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown') (e.preventDefault(), select(active + 1))
    else if (e.key === 'ArrowUp') (e.preventDefault(), select(active - 1))
    else if (e.key === 'Enter' && shown[active]) {
      e.preventDefault()
      location.hash = shown[active].id
      closeSearch()
    }
  })
  addEventListener('keydown', (e) => {
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || '')
    if (e.key === 'Escape' && !dialog.hidden) closeSearch()
    else if (((e.key === 'k' || e.key === 'K') && (e.metaKey || e.ctrlKey)) || (e.key === '/' && !typing)) {
      e.preventDefault()
      openSearch()
    }
  })

  /* ---------- hash links ---------- */
  addEventListener('hashchange', () => {
    const el = document.getElementById(location.hash.slice(1))
    if (el) el.scrollIntoView()
  })

  /* ---------- start ---------- */
  enhanceCode()
  applyLang(lang(), false)
})()
