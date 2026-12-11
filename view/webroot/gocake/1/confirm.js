// gocake: asks before an element with data-confirm-message acts.
// FormHelper writes the attribute for its "confirm" option; with the
// bootstrap template set there is no inline handler, so a page under a
// strict Content-Security-Policy loads this file instead. The listener
// runs in the capture phase, before the element's own handlers, and a
// cancelled question stops the click (and so the form submission).
document.addEventListener("click", function (event) {
  var target = event.target instanceof Element ? event.target.closest("[data-confirm-message]") : null;
  if (target && !window.confirm(target.getAttribute("data-confirm-message"))) {
    event.preventDefault();
    event.stopImmediatePropagation();
  }
}, true);
