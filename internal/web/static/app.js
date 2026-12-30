(function () {
  // --- 1. Cập nhật trực tiếp danh sách công việc qua SSE ---
  function initTaskSSE() {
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

    const es = new EventSource("/tasks/events");
    es.addEventListener("tasks", function () {
      refreshTasks();
    });

    window.addEventListener("beforeunload", function () {
      es.close();
    });
  }

  // --- 2. Khu vực File đính kèm kiểu Microsoft Teams (DataTransfer + kéo thả + đánh dấu xóa hoàn tác) ---
  function initAttachmentUploader() {
    const container = document.getElementById("att-uploader");
    if (!container) {
      return;
    }

    const input = document.getElementById("attachments");
    const dropzone = document.getElementById("att-dropzone");
    const newList = document.getElementById("att-new-list");
    const counter = document.getElementById("att-counter");
    const errorBox = document.getElementById("att-client-error");
    if (!input || !dropzone || !newList) {
      return;
    }

    const maxFiles = parseInt(container.dataset.maxFiles || "5", 10);
    const maxBytes = parseInt(container.dataset.maxBytes || String(5 * 1024 * 1024), 10);
    const allowedExts = new Set([".pdf", ".doc", ".docx", ".xls", ".xlsx", ".png", ".jpg", ".jpeg"]);

    let pendingFiles = [];
    let previewURLs = [];

    function getExt(name) {
      const idx = name.lastIndexOf(".");
      return idx >= 0 ? name.slice(idx).toLowerCase() : "";
    }

    function fileBadge(name) {
      const ext = getExt(name);
      if (ext === ".png" || ext === ".jpg" || ext === ".jpeg") return { label: "IMG", cls: "att-icon-img", isImage: true };
      if (ext === ".pdf") return { label: "PDF", cls: "att-icon-pdf", isImage: false };
      if (ext === ".doc" || ext === ".docx") return { label: "DOC", cls: "att-icon-doc", isImage: false };
      if (ext === ".xls" || ext === ".xlsx") return { label: "XLS", cls: "att-icon-xls", isImage: false };
      return { label: "FILE", cls: "att-icon-file", isImage: false };
    }

    function formatSize(bytes) {
      if (bytes >= 1024 * 1024) return (bytes / (1024 * 1024)).toFixed(2) + " MB";
      if (bytes >= 1024) return (bytes / 1024).toFixed(1) + " KB";
      return bytes + " B";
    }

    function countActiveExisting() {
      const checkboxes = container.querySelectorAll(".att-remove-input");
      let active = 0;
      checkboxes.forEach(function (cb) {
        if (!cb.checked) active++;
      });
      return active;
    }

    function showError(messages) {
      if (!errorBox) return;
      if (!messages || messages.length === 0) {
        errorBox.hidden = true;
        errorBox.textContent = "";
        return;
      }
      errorBox.textContent = messages.join(" ");
      errorBox.hidden = false;
    }

    function updateCounter() {
      const total = countActiveExisting() + pendingFiles.length;
      if (counter) {
        counter.textContent = total + "/" + maxFiles + " tệp";
        counter.classList.toggle("att-counter-full", total >= maxFiles);
      }
      dropzone.classList.toggle("att-dropzone-full", total >= maxFiles);
    }

    function syncFileInput() {
      if (typeof DataTransfer === "undefined") {
        return;
      }
      const dt = new DataTransfer();
      pendingFiles.forEach(function (f) {
        dt.items.add(f);
      });
      input.files = dt.files;
    }

    function revokePreviewURLs() {
      previewURLs.forEach(function (u) {
        URL.revokeObjectURL(u);
      });
      previewURLs = [];
    }

    function renderPendingList() {
      revokePreviewURLs();
      newList.textContent = "";

      if (pendingFiles.length === 0) {
        newList.hidden = true;
        updateCounter();
        return;
      }

      newList.hidden = false;
      pendingFiles.forEach(function (file, index) {
        const badge = fileBadge(file.name);
        const card = document.createElement("div");
        card.className = "att-card att-card-pending";

        if (badge.isImage && typeof URL !== "undefined" && URL.createObjectURL) {
          const blobURL = URL.createObjectURL(file);
          previewURLs.push(blobURL);
          const img = document.createElement("img");
          img.className = "att-thumb";
          img.src = blobURL;
          img.alt = file.name;
          card.appendChild(img);
        } else {
          const icon = document.createElement("span");
          icon.className = "att-icon " + badge.cls;
          icon.setAttribute("aria-hidden", "true");
          icon.textContent = badge.label;
          card.appendChild(icon);
        }

        const info = document.createElement("div");
        info.className = "att-info";

        const nameEl = document.createElement("span");
        nameEl.className = "att-name";
        nameEl.title = file.name;
        nameEl.textContent = file.name;
        info.appendChild(nameEl);

        const meta = document.createElement("div");
        meta.className = "att-meta";
        meta.textContent = formatSize(file.size) + " · Chờ tải lên";
        info.appendChild(meta);

        card.appendChild(info);

        const actions = document.createElement("div");
        actions.className = "att-card-actions";
        const removeBtn = document.createElement("button");
        removeBtn.type = "button";
        removeBtn.className = "att-remove-btn";
        removeBtn.title = "Gỡ tệp này";
        removeBtn.setAttribute("aria-label", "Gỡ tệp " + file.name);
        removeBtn.textContent = "×";
        removeBtn.addEventListener("click", function () {
          pendingFiles.splice(index, 1);
          syncFileInput();
          renderPendingList();
          showError([]);
        });
        actions.appendChild(removeBtn);
        card.appendChild(actions);

        newList.appendChild(card);
      });

      updateCounter();
    }

    function addCandidateFiles(fileList) {
      const errors = [];
      const incoming = Array.from(fileList || []);

      incoming.forEach(function (file) {
        const ext = getExt(file.name);
        if (!allowedExts.has(ext)) {
          errors.push("Tệp \"" + file.name + "\" không đúng định dạng cho phép (PDF, DOC/DOCX, XLS/XLSX, PNG, JPEG).");
          return;
        }
        if (file.size <= 0) {
          errors.push("Tệp \"" + file.name + "\" đang bị rỗng (0 byte).");
          return;
        }
        if (file.size > maxBytes) {
          errors.push("Tệp \"" + file.name + "\" vượt quá dung lượng tối đa 5 MB.");
          return;
        }
        const isDup = pendingFiles.some(function (p) {
          return p.name === file.name && p.size === file.size && p.lastModified === file.lastModified;
        });
        if (isDup) {
          return;
        }
        if (countActiveExisting() + pendingFiles.length >= maxFiles) {
          errors.push("Mỗi công việc chỉ được đính kèm tối đa " + maxFiles + " tệp.");
          return;
        }
        pendingFiles.push(file);
      });

      syncFileInput();
      renderPendingList();
      showError(errors);
    }

    input.addEventListener("change", function () {
      if (input.files && input.files.length > 0) {
        addCandidateFiles(input.files);
      }
    });

    ["dragenter", "dragover"].forEach(function (evtName) {
      dropzone.addEventListener(evtName, function (e) {
        e.preventDefault();
        e.stopPropagation();
        dropzone.classList.add("att-dropzone-over");
      });
    });

    ["dragleave", "drop"].forEach(function (evtName) {
      dropzone.addEventListener(evtName, function (e) {
        e.preventDefault();
        e.stopPropagation();
        dropzone.classList.remove("att-dropzone-over");
      });
    });

    dropzone.addEventListener("drop", function (e) {
      if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length > 0) {
        addCandidateFiles(e.dataTransfer.files);
      }
    });

    // Đánh dấu xóa (có thể hoàn tác) cho các tệp đã lưu ở trang Sửa
    container.addEventListener("click", function (e) {
      const btn = e.target.closest("[data-att-toggle]");
      if (!btn) return;
      const card = btn.closest(".att-card");
      if (!card) return;
      const cb = card.querySelector(".att-remove-input");
      const statusText = card.querySelector(".att-status-text");
      if (!cb) return;

      // Nếu người dùng bấm Hoàn tác nhưng tổng tệp đang đủ 5 -> nhắc gỡ bớt tệp mới trước.
      if (cb.checked && countActiveExisting() + pendingFiles.length >= maxFiles) {
        showError(["Đã đạt tối đa " + maxFiles + " tệp. Hãy gỡ bớt tệp chờ tải lên trước khi hoàn tác."]);
        return;
      }

      cb.checked = !cb.checked;
      card.classList.toggle("att-card-marked", cb.checked);
      if (cb.checked) {
        btn.textContent = "Hoàn tác";
        btn.title = "Giữ lại tệp này";
        if (statusText) statusText.textContent = "Sẽ xóa khi lưu";
      } else {
        btn.textContent = "×";
        btn.title = "Đánh dấu xóa khi lưu";
        if (statusText) statusText.textContent = "Đã lưu";
      }
      showError([]);
      updateCounter();
    });

    window.addEventListener("beforeunload", revokePreviewURLs);
    updateCounter();
  }

  // --- 3. Hộp thoại phóng to ảnh (Lightbox) ---
  function initImageLightbox() {
    const modal = document.getElementById("att-lightbox");
    if (!modal) {
      return;
    }

    const imgEl = document.getElementById("att-lightbox-img");
    const titleEl = document.getElementById("att-lightbox-title");
    const downloadEl = document.getElementById("att-lightbox-download");

    function closeLightbox() {
      modal.hidden = true;
      document.body.classList.remove("lightbox-open");
      if (imgEl) imgEl.src = "";
    }

    function openLightbox(src, name) {
      if (imgEl) {
        imgEl.src = src;
        imgEl.alt = name || "";
      }
      if (titleEl) {
        titleEl.textContent = name || "Ảnh đính kèm";
      }
      if (downloadEl) {
        downloadEl.href = src + (src.indexOf("?") >= 0 ? "&" : "?") + "download=1";
      }
      modal.hidden = false;
      document.body.classList.add("lightbox-open");
    }

    document.addEventListener("click", function (e) {
      const trigger = e.target.closest("[data-lightbox-src]");
      if (trigger) {
        e.preventDefault();
        openLightbox(trigger.getAttribute("data-lightbox-src"), trigger.getAttribute("data-lightbox-name"));
        return;
      }
      if (e.target.closest("[data-lightbox-close]")) {
        closeLightbox();
      }
    });

    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && !modal.hidden) {
        closeLightbox();
      }
    });
  }

  initTaskSSE();
  initAttachmentUploader();
  initImageLightbox();
})();
