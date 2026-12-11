// gocake documentation: theme switch, menu button and search.
(function () {
  "use strict";

  var root = document.documentElement;
  var dark = window.matchMedia("(prefers-color-scheme: dark)");

  // Theme. Without a remembered choice the page follows prefers-color-scheme
  // through the CSS alone; the button stores an explicit choice.
  function currentTheme() {
    return root.dataset.theme || (dark.matches ? "dark" : "light");
  }
  var themeButton = document.querySelector(".theme-button");
  function labelTheme() {
    var next = currentTheme() === "dark" ? "light" : "dark";
    themeButton.textContent = next === "dark" ? "Dark" : "Light";
    themeButton.setAttribute("aria-label", "Switch to the " + next + " theme");
  }
  if (themeButton) {
    labelTheme();
    themeButton.addEventListener("click", function () {
      var next = currentTheme() === "dark" ? "light" : "dark";
      root.dataset.theme = next;
      try { localStorage.setItem("gocake-theme", next); } catch (e) { /* private mode */ }
      labelTheme();
    });
    dark.addEventListener("change", labelTheme);
  }

  // Menu on narrow screens.
  var menuButton = document.querySelector(".menu-button");
  var sidebar = document.getElementById("sidebar");
  if (menuButton && sidebar) {
    menuButton.addEventListener("click", function () {
      var open = sidebar.classList.toggle("open");
      menuButton.setAttribute("aria-expanded", open ? "true" : "false");
    });
  }

  // Search over /search-index.json, loaded the first time the box is used.
  var input = document.getElementById("search-input");
  var results = document.getElementById("search-results");
  if (!input || !results) return;
  var index = null;
  var loading = null;

  function load() {
    if (!loading) {
      loading = fetch(input.dataset.index)
        .then(function (r) { return r.json(); })
        .then(function (data) { index = data; })
        .catch(function () { index = []; });
    }
    return loading;
  }

  // A page scores for every query word found in its title, headings,
  // summary or text, with the title counting most. Every word must match.
  function search(query) {
    var words = query.toLowerCase().split(/\s+/).filter(Boolean);
    var hits = [];
    index.forEach(function (page) {
      var score = 0;
      var anchor = null;
      var title = page.title.toLowerCase();
      var text = (page.summary + " " + page.text).toLowerCase();
      for (var i = 0; i < words.length; i++) {
        var w = words[i];
        var s = 0;
        if (title.indexOf(w) >= 0) s += 10;
        (page.headings || []).forEach(function (h) {
          if (h.title.toLowerCase().indexOf(w) >= 0) {
            s += 5;
            if (!anchor) anchor = h;
          }
        });
        if (text.indexOf(w) >= 0) s += 1;
        if (s === 0) return;
        score += s;
      }
      hits.push({ page: page, anchor: anchor, score: score });
    });
    hits.sort(function (a, b) { return b.score - a.score; });
    return hits.slice(0, 12);
  }

  function render(hits) {
    results.textContent = "";
    if (hits.length === 0) {
      var li = document.createElement("li");
      li.className = "empty";
      li.textContent = "No pages match.";
      results.appendChild(li);
    }
    hits.forEach(function (hit) {
      var li = document.createElement("li");
      var a = document.createElement("a");
      a.href = hit.page.url + (hit.anchor ? "#" + hit.anchor.id : "");
      a.textContent = hit.anchor ? hit.page.title + " › " + hit.anchor.title : hit.page.title;
      var small = document.createElement("small");
      small.textContent = hit.page.group + (hit.page.summary ? " · " + hit.page.summary : "");
      a.appendChild(small);
      li.appendChild(a);
      results.appendChild(li);
    });
    results.hidden = false;
  }

  function update() {
    var q = input.value.trim();
    if (q === "") {
      results.hidden = true;
      return;
    }
    load().then(function () { render(search(q)); });
  }

  input.addEventListener("focus", load);
  input.addEventListener("input", update);
  input.addEventListener("keydown", function (e) {
    var links = Array.prototype.slice.call(results.querySelectorAll("a"));
    var at = links.indexOf(document.activeElement);
    if (e.key === "ArrowDown" && links.length) {
      e.preventDefault();
      links[0].focus();
    } else if (e.key === "Enter" && links.length && at < 0) {
      e.preventDefault();
      window.location.href = links[0].href;
    } else if (e.key === "Escape") {
      results.hidden = true;
    }
  });
  results.addEventListener("keydown", function (e) {
    var links = Array.prototype.slice.call(results.querySelectorAll("a"));
    var at = links.indexOf(document.activeElement);
    if (e.key === "ArrowDown" && at < links.length - 1) {
      e.preventDefault();
      links[at + 1].focus();
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      if (at > 0) links[at - 1].focus(); else input.focus();
    } else if (e.key === "Escape") {
      results.hidden = true;
      input.focus();
    }
  });
  document.addEventListener("click", function (e) {
    if (!e.target.closest(".search")) results.hidden = true;
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "/" && document.activeElement !== input &&
        !/^(INPUT|TEXTAREA)$/.test(document.activeElement.tagName)) {
      e.preventDefault();
      input.focus();
    }
  });
})();
