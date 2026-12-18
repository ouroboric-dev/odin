// The Motion switch of the new run view: one switch for all motion. This script runs in the head, before the body, so
// nothing moves before the choice is applied. data-motion="off" on the root stops every animation and transition
// (page.css); it is set when the switch is off and when the system asks for reduced motion, which wins.
//
//   YggMotion.state(saved, reduced) -> { on, locked }: whether things move; locked when the system decides
//   YggMotion.saved()               -> the choice kept: "on" or "off"
//   YggMotion.on()                  -> whether things move now
//   YggMotion.locked()              -> whether the system asks for reduced motion
//   YggMotion.choose(on)            -> keeps the choice and applies it
//   YggMotion.watch(callback)       -> calls back when the system's wish changes
var YggMotion = (function () {
  'use strict';
  var KEY = 'ygg-graph-motion';
  var QUERY = '(prefers-reduced-motion: reduce)';

  function state(saved, reduced) {
    if (reduced) return { on: false, locked: true };
    return { on: saved !== 'off', locked: false };
  }

  function saved() {
    try {
      return localStorage.getItem(KEY) === 'off' ? 'off' : 'on';
    } catch (e) {
      return 'on'; // the browser keeps nothing: the choice holds for this visit only
    }
  }

  function reduced() {
    try { return matchMedia(QUERY).matches; } catch (e) { return false; }
  }

  function current() { return state(saved(), reduced()); }
  function on() { return current().on; }
  function locked() { return current().locked; }

  function apply() {
    var root = document.documentElement;
    if (on()) delete root.dataset.motion;
    else root.dataset.motion = 'off';
  }

  function choose(yes) {
    try {
      if (yes) localStorage.removeItem(KEY);
      else localStorage.setItem(KEY, 'off');
    } catch (e) { /* the browser keeps nothing */ }
    apply();
  }

  function watch(callback) {
    try {
      matchMedia(QUERY).addEventListener('change', function () { apply(); callback(); });
    } catch (e) { /* no media query: the system's wish is read once */ }
  }

  apply();
  return { state: state, saved: saved, on: on, locked: locked, choose: choose, watch: watch };
})();
