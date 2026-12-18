// The mode of the page: data-theme on the root is light or dark, or absent for the system's mode. This script runs in the
// head, before the body, so the page is never drawn in the other mode first. page.js sets the mode with choose.
//
//   YggMode.saved()       ->  the mode kept: "light", "dark" or "system"
//   YggMode.choose(mode)  ->  applies a mode and keeps it ("system" keeps nothing)
var YggMode = (function () {
  'use strict';
  var KEY = 'ygg-graph-mode'; // the old page's key too: a mode chosen there holds here

  function saved() {
    try {
      var mode = localStorage.getItem(KEY);
      return mode === 'light' || mode === 'dark' ? mode : 'system';
    } catch (e) {
      return 'system'; // the browser keeps nothing: the mode follows the system
    }
  }

  function apply(mode) {
    var root = document.documentElement;
    if (mode === 'light' || mode === 'dark') root.dataset.theme = mode;
    else delete root.dataset.theme;
  }

  function choose(mode) {
    apply(mode);
    try {
      if (mode === 'light' || mode === 'dark') localStorage.setItem(KEY, mode);
      else localStorage.removeItem(KEY);
    } catch (e) { /* the browser keeps nothing: the mode holds for this visit */ }
  }

  apply(saved());
  return { saved: saved, choose: choose };
})();
