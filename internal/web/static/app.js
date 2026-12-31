(function () {
  // Cập nhật trực tiếp danh sách công việc qua Server-Sent Events (SSE)
  const root = document.getElementById("tasks-live-root");
  if (!root || typeof window.EventSource === "undefined") {
    return;
  }

  let refreshing = false;
  let queued = false;

  async function refreshTasks() {
    if (refreshing) {
      queued = true;
      return;
    }
    refreshing = true;
    try {
      const res = await fetch(window.location.href, {
        headers: { "X-Requested-With": "live-refresh" },
        credentials: "same-origin",
        cache: "no-store",
      });
      if (!res.ok || res.redirected) {
        return;
      }
      const html = await res.text();
      const doc = new DOMParser().parseFromString(html, "text/html");

      for (const id of ["tasks-count", "tasks-export-slot", "tasks-table-container"]) {
        const nextEl = doc.getElementById(id);
        const curEl = document.getElementById(id);
        if (nextEl && curEl) {
          curEl.innerHTML = nextEl.innerHTML;
        }
      }
    } catch (_) {
      // Bỏ qua lỗi mạng thoáng qua; EventSource sẽ tự kết nối lại.
    } finally {
      refreshing = false;
      if (queued) {
        queued = false;
        refreshTasks();
      }
    }
  }

  let es = null;
  const connectTimer = window.setTimeout(function () {
    es = new EventSource("/tasks/events");
    es.addEventListener("tasks", function () {
      refreshTasks();
    });
  }, 150);

  window.addEventListener("beforeunload", function () {
    window.clearTimeout(connectTimer);
    if (es) {
      es.close();
    }
  });
})();
