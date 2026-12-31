(function () {
  // Hộp thoại phóng to ảnh (Lightbox cỡ lớn + nút phóng to 100%)
  const modal = document.getElementById("att-lightbox");
  if (!modal) {
    return;
  }

  const imgEl = document.getElementById("att-lightbox-img");
  const bodyEl = document.getElementById("att-lightbox-body");
  const titleEl = document.getElementById("att-lightbox-title");
  const downloadEl = document.getElementById("att-lightbox-download");
  const zoomBtn = document.getElementById("att-lightbox-zoom");

  function setZoomed(zoomed) {
    if (bodyEl) {
      bodyEl.classList.toggle("lightbox-zoomed", zoomed);
    }
    if (zoomBtn) {
      zoomBtn.textContent = zoomed ? "Vừa khung" : "Phóng to 100%";
    }
  }

  function closeLightbox() {
    modal.hidden = true;
    setZoomed(false);
    const upModal = document.getElementById("att-upload-modal");
    if (!upModal || upModal.hidden) {
      document.body.classList.remove("modal-open");
    }
    if (imgEl) imgEl.src = "";
  }

  function openLightbox(src, name) {
    if (!src) return;
    setZoomed(false);
    if (imgEl) {
      imgEl.src = src;
      imgEl.alt = name || "";
    }
    if (titleEl) {
      titleEl.textContent = name || "Ảnh đính kèm";
    }
    if (downloadEl) {
      if (src.startsWith("blob:")) {
        downloadEl.hidden = true;
      } else {
        downloadEl.hidden = false;
        downloadEl.href = src + (src.indexOf("?") >= 0 ? "&" : "?") + "download=1";
      }
    }
    modal.hidden = false;
    document.body.classList.add("modal-open");
  }

  if (zoomBtn) {
    zoomBtn.addEventListener("click", function () {
      const isZoomed = bodyEl && bodyEl.classList.contains("lightbox-zoomed");
      setZoomed(!isZoomed);
    });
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
})();
