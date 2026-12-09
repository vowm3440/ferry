(async function () {
  var receipt = document.currentScript.dataset.legacyRead;
  try {
    if (location.origin !== 'http://wails.localhost') return;
    var theme = localStorage.getItem('ferry.theme');
    var language = localStorage.getItem('ferry.language');
    await fetch('/legacy-boot', {
      method: 'POST', headers: {'Content-Type':'application/json','X-Ferry-Migration':receipt},
      body: JSON.stringify({theme:['system','dark','light'].includes(theme) ? theme : null,
        language:['zh-CN','en-US'].includes(language) ? language : null}),
      signal: AbortSignal.timeout(5000)
    });
  } catch (_) {} finally { location.replace('/'); }
})();
