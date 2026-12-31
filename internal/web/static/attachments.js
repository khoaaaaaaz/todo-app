(function () {
  // Quản lý File đính kèm: nút gọn, modal kéo-thả kiểu Google Drive, thẻ Teams,
  // cộng dồn tệp qua DataTransfer và đánh dấu xóa có thể hoàn tác.
  const container = document.getElementById("att-uploader");
  if (!container) {
    return;
  }

  const input = document.getElementById("attachments");
  const dropzone = document.getElementById("att-dropzone");
  const newList = document.getElementById("att-new-list");
  const modalList = document.getElementById("att-modal-list");
  const counter = document.getElementById("att-counter");
  const modalCounter = document.getElementById("att-modal-counter");
  const emptyHint = document.getElementById("att-empty-hint");
  const errorBox = document.getElementById("att-client-error");
  const modalErrorBox = document.getElementById("att-modal-error");
  const openModalBtn = document.getElementById("att-open-modal-btn");
  const uploadModal = document.getElementById("att-upload-modal");

  if (!input || !newList) {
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
    let active = 0;
    container.querySelectorAll(".att-remove-input").forEach(function (cb) {
      if (!cb.checked) active++;
    });
    return active;
  }

  function countTotalExistingNodes() {
    return container.querySelectorAll(".att-remove-input").length;
  }

  function showError(messages) {
    const text = messages && messages.length > 0 ? messages.join(" ") : "";
    [errorBox, modalErrorBox].forEach(function (box) {
      if (!box) return;
      box.textContent = text;
      box.hidden = !text;
    });
  }

  function updateCounter() {
    const total = countActiveExisting() + pendingFiles.length;
    const label = total + "/" + maxFiles + " tệp";
    const isFull = total >= maxFiles;
    [counter, modalCounter].forEach(function (el) {
      if (!el) return;
      el.textContent = label;
      el.classList.toggle("att-counter-full", isFull);
    });
    if (dropzone) {
      dropzone.classList.toggle("att-dropzone-full", isFull);
    }
    if (emptyHint) {
      emptyHint.hidden = countTotalExistingNodes() > 0 || pendingFiles.length > 0;
    }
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

  function buildPendingCard(file, index, blobURL) {
    const badge = fileBadge(file.name);
    const card = document.createElement("div");
    card.className = "att-card att-card-pending";

    if (badge.isImage && blobURL) {
      const iconLink = document.createElement("a");
      iconLink.className = "att-icon " + badge.cls;
      iconLink.href = blobURL;
      iconLink.setAttribute("data-lightbox-src", blobURL);
      iconLink.setAttribute("data-lightbox-name", file.name);
      iconLink.title = "Bấm để xem ảnh";
      iconLink.textContent = badge.label;
      card.appendChild(iconLink);
    } else {
      const icon = document.createElement("span");
      icon.className = "att-icon " + badge.cls;
      icon.setAttribute("aria-hidden", "true");
      icon.textContent = badge.label;
      card.appendChild(icon);
    }

    const info = document.createElement("div");
    info.className = "att-info";

    if (badge.isImage && blobURL) {
      const nameLink = document.createElement("a");
      nameLink.className = "att-name";
      nameLink.href = blobURL;
      nameLink.setAttribute("data-lightbox-src", blobURL);
      nameLink.setAttribute("data-lightbox-name", file.name);
      nameLink.title = file.name;
      nameLink.textContent = file.name;
      info.appendChild(nameLink);
    } else {
      const nameEl = document.createElement("span");
      nameEl.className = "att-name";
      nameEl.title = file.name;
      nameEl.textContent = file.name;
      info.appendChild(nameEl);
    }

    const meta = document.createElement("div");
    meta.className = "att-meta";
    meta.textContent = formatSize(file.size) + " · Chờ tải lên";
    info.appendChild(meta);
    card.appendChild(info);

    const actions = document.createElement("div");
    actions.className = "att-card-actions";
    if (badge.isImage && blobURL) {
      const viewBtn = document.createElement("button");
      viewBtn.type = "button";
      viewBtn.className = "att-action-btn";
      viewBtn.setAttribute("data-lightbox-src", blobURL);
      viewBtn.setAttribute("data-lightbox-name", file.name);
      viewBtn.title = "Xem ảnh";
      viewBtn.textContent = "Xem";
      actions.appendChild(viewBtn);
    }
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

    return card;
  }

  function renderPendingList() {
    revokePreviewURLs();
    newList.textContent = "";
    if (modalList) modalList.textContent = "";

    if (pendingFiles.length === 0) {
      newList.hidden = true;
      if (modalList) modalList.hidden = true;
      updateCounter();
      return;
    }

    newList.hidden = false;
    if (modalList) modalList.hidden = false;

    pendingFiles.forEach(function (file, index) {
      const badge = fileBadge(file.name);
      let blobURL = "";
      if (badge.isImage && typeof URL !== "undefined" && URL.createObjectURL) {
        blobURL = URL.createObjectURL(file);
        previewURLs.push(blobURL);
      }
      newList.appendChild(buildPendingCard(file, index, blobURL));
      if (modalList) {
        modalList.appendChild(buildPendingCard(file, index, blobURL));
      }
    });

    updateCounter();
  }

  function addCandidateFiles(fileList) {
    const errors = [];
    Array.from(fileList || []).forEach(function (file) {
      const ext = getExt(file.name);
      if (!allowedExts.has(ext)) {
        errors.push('Tệp "' + file.name + '" không đúng định dạng cho phép (PDF, DOC/DOCX, XLS/XLSX, PNG, JPEG).');
        return;
      }
      if (file.size <= 0) {
        errors.push('Tệp "' + file.name + '" đang bị rỗng (0 byte).');
        return;
      }
      if (file.size > maxBytes) {
        errors.push('Tệp "' + file.name + '" vượt quá dung lượng tối đa 5 MB.');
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

  function openUploadModal() {
    if (!uploadModal) {
      input.click();
      return;
    }
    showError([]);
    uploadModal.hidden = false;
    document.body.classList.add("modal-open");
  }

  function closeUploadModal() {
    if (!uploadModal) return;
    uploadModal.hidden = true;
    const lb = document.getElementById("att-lightbox");
    if (!lb || lb.hidden) {
      document.body.classList.remove("modal-open");
    }
  }

  if (openModalBtn) {
    openModalBtn.addEventListener("click", openUploadModal);
  }

  if (uploadModal) {
    uploadModal.addEventListener("click", function (e) {
      if (e.target.closest("[data-upload-modal-close]")) {
        closeUploadModal();
      }
    });
    document.addEventListener("keydown", function (e) {
      const lb = document.getElementById("att-lightbox");
      if (e.key === "Escape" && !uploadModal.hidden && (!lb || lb.hidden)) {
        closeUploadModal();
      }
    });
  }

  input.addEventListener("change", function () {
    if (input.files && input.files.length > 0) {
      addCandidateFiles(input.files);
    } else {
      // Khôi phục input.files nếu người dùng bấm Cancel trong hộp thoại chọn tệp
      syncFileInput();
    }
  });

  const form = container.closest("form");
  if (form) {
    form.addEventListener("submit", function () {
      syncFileInput();
      const submitBtn = form.querySelector('button[type="submit"]');
      if (submitBtn && !submitBtn.disabled) {
        submitBtn.disabled = true;
        submitBtn.textContent = pendingFiles.length > 0 ? "Đang tải lên..." : "Đang lưu...";
      }
    });
  }

  if (dropzone) {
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
  }

  // Đánh dấu xóa (có thể hoàn tác) cho các tệp đã lưu ở trang Sửa
  container.addEventListener("click", function (e) {
    const btn = e.target.closest("[data-att-toggle]");
    if (!btn) return;
    const card = btn.closest(".att-card");
    if (!card) return;
    const cb = card.querySelector(".att-remove-input");
    const statusText = card.querySelector(".att-status-text");
    if (!cb) return;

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
})();
