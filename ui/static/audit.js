// Helps on the phone: position at the start of a visit, answers that survive a
// lost connection, and smaller photos. The pages also work without it.
(function () {
  'use strict';

  // Position. The form is sent in any case, with or without a position.
  document.querySelectorAll('form[data-locate]').forEach(function (form) {
    form.addEventListener('submit', function (event) {
      if (form.dataset.done || !navigator.geolocation) return;
      event.preventDefault();
      form.dataset.done = '1';
      var text = form.querySelector('[data-locate-text]');
      form.querySelector('button').disabled = true;
      text.textContent = 'Looking for the position…';
      var sent = false;
      function send() {
        if (sent) return;
        sent = true;
        form.submit();
      }
      setTimeout(send, 20000); // nobody answered the question of the browser
      navigator.geolocation.getCurrentPosition(function (p) {
        form.elements.lat.value = p.coords.latitude.toFixed(6);
        form.elements.lon.value = p.coords.longitude.toFixed(6);
        form.elements.accuracy.value = Math.round(p.coords.accuracy);
        send();
      }, send, { enableHighAccuracy: true, timeout: 12000, maximumAge: 30000 });
    });
  });

  // Draft. Typed answers stay in the browser until the server has a newer
  // version of the visit, which means that they have arrived.
  var sheet = document.getElementById('sheet');
  if (sheet) {
    var key = 'visit-' + sheet.dataset.draft;
    var fields = Array.from(sheet.elements).filter(function (e) { return e.name && e.type !== 'hidden'; });
    var restore = function () {
      var draft = null;
      try { draft = JSON.parse(localStorage.getItem(key)); } catch (e) { /* damaged or blocked */ }
      if (!draft || draft.version !== sheet.dataset.version) {
        try { localStorage.removeItem(key); } catch (e) { /* blocked */ }
        return;
      }
      fields.forEach(function (e) {
        if (e.type === 'radio') e.checked = draft.values[e.name] === e.value;
        else if (e.name in draft.values) e.value = draft.values[e.name];
      });
      document.getElementById('draft').hidden = false;
    };
    var keep = function () {
      var values = {};
      fields.forEach(function (e) {
        if (e.type !== 'radio' || e.checked) values[e.name] = e.value;
      });
      try { localStorage.setItem(key, JSON.stringify({ version: sheet.dataset.version, values: values })); } catch (e) { /* full or blocked */ }
    };
    restore();
    sheet.addEventListener('input', keep);
    sheet.addEventListener('change', keep);
    sheet.addEventListener('submit', function (event) {
      if (navigator.onLine === false) {
        event.preventDefault();
        alert('There is no connection. Your answers stay on this phone. Try again when you are online.');
      }
    });
  }

  // Photos. Large ones are scaled to 1600 pixels before they are sent.
  document.querySelectorAll('form[data-shrink]').forEach(function (form) {
    var input = form.querySelector('input[type=file]');
    var ready = Promise.resolve();
    input.addEventListener('change', function () {
      var file = input.files[0];
      if (!file || !window.createImageBitmap || !window.DataTransfer) return;
      ready = createImageBitmap(file).then(function (picture) {
        var scale = Math.min(1, 1600 / Math.max(picture.width, picture.height));
        if (scale === 1 && file.size < 1500000) return;
        var canvas = document.createElement('canvas');
        canvas.width = Math.round(picture.width * scale);
        canvas.height = Math.round(picture.height * scale);
        canvas.getContext('2d').drawImage(picture, 0, 0, canvas.width, canvas.height);
        return new Promise(function (done) {
          canvas.toBlob(function (blob) {
            if (blob && blob.size < file.size) {
              var list = new DataTransfer();
              list.items.add(new File([blob], 'photo.jpg', { type: 'image/jpeg' }));
              input.files = list.files;
            }
            done();
          }, 'image/jpeg', 0.82);
        });
      }).catch(function () { /* the server will say what is wrong */ });
    });
    form.addEventListener('submit', function (event) {
      if (form.dataset.done) return;
      event.preventDefault();
      form.querySelector('button').disabled = true;
      ready.then(function () {
        form.dataset.done = '1';
        form.submit();
      });
    });
  });
})();
