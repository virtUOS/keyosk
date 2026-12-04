// The notice of a change to the user's models: a popup on the first page
// after the change, then a note in the corner whose Details button opens the
// popup again.
//
// Closing the popup in any way sends its OK form, which records it as seen,
// so it does not open again on the next page: Escape and a click on the
// backdrop do what the button does.
//
// The page includes this only with the notice, but it must never stop
// another script on the page, so it does nothing when the popup is absent.
(function () {
  const dialog = document.getElementById('model-notice');
  if (!dialog) return;
  const seen = document.getElementById('model-notice-seen');

  function acknowledge() {
    if (seen) seen.requestSubmit();
  }

  // Escape: the browser would only close the dialog.
  dialog.addEventListener('cancel', e => {
    e.preventDefault();
    acknowledge();
  });

  // A click on the backdrop reaches the dialog itself, at a point outside
  // its box. A click inside, or one a key made on a button, does not count.
  dialog.addEventListener('click', e => {
    if (e.target !== dialog) return;
    const r = dialog.getBoundingClientRect();
    if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) {
      acknowledge();
    }
  });

  document.querySelectorAll('[data-open-notice]').forEach(btn =>
    btn.addEventListener('click', () => dialog.showModal()));

  if (dialog.hasAttribute('data-open')) dialog.showModal();
})();
