(function () {
  // Bộ chọn ngày tùy chỉnh hiện đại: hiển thị DD / MM / YYYY to rõ, gửi chuẩn YYYY-MM-DD về server
  const inputs = document.querySelectorAll('input[type="date"]');
  if (!inputs.length) {
    return;
  }

  const monthNames = [
    "Tháng 1", "Tháng 2", "Tháng 3", "Tháng 4", "Tháng 5", "Tháng 6",
    "Tháng 7", "Tháng 8", "Tháng 9", "Tháng 10", "Tháng 11", "Tháng 12",
  ];
  const weekdays = ["T2", "T3", "T4", "T5", "T6", "T7", "CN"];
  const calendarIconSVG =
    '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">' +
    '<rect x="3" y="4" width="18" height="18" rx="3"/>' +
    '<line x1="16" y1="2" x2="16" y2="6"/><line x1="8" y1="2" x2="8" y2="6"/><line x1="3" y1="10" x2="21" y2="10"/>' +
    "</svg>";

  let openPopover = null;

  function pad2(n) {
    return n < 10 ? "0" + n : String(n);
  }

  function toISO(y, m, d) {
    return y + "-" + pad2(m + 1) + "-" + pad2(d);
  }

  function parseISO(str) {
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec((str || "").trim());
    if (!m) return null;
    const y = parseInt(m[1], 10);
    const mo = parseInt(m[2], 10) - 1;
    const d = parseInt(m[3], 10);
    const dt = new Date(y, mo, d);
    if (dt.getFullYear() !== y || dt.getMonth() !== mo || dt.getDate() !== d) {
      return null;
    }
    return { year: y, month: mo, day: d };
  }

  function formatDisplay(isoStr) {
    const p = parseISO(isoStr);
    if (!p) return "";
    return pad2(p.day) + " / " + pad2(p.month + 1) + " / " + p.year;
  }

  function closeActive() {
    if (!openPopover) return;
    openPopover.popover.hidden = true;
    openPopover.trigger.setAttribute("aria-expanded", "false");
    openPopover.wrap.classList.remove("dp-open");
    openPopover = null;
  }

  function enhanceDateInput(input) {
    if (input.dataset.dpEnhanced === "1") return;
    input.dataset.dpEnhanced = "1";

    const isRequired = input.hasAttribute("required");
    const wrap = document.createElement("div");
    wrap.className = "dp-wrap";
    input.parentNode.insertBefore(wrap, input);
    wrap.appendChild(input);
    input.classList.add("dp-native-hidden");
    input.setAttribute("tabindex", "-1");
    input.setAttribute("aria-hidden", "true");

    const trigger = document.createElement("button");
    trigger.type = "button";
    trigger.className = "dp-trigger";
    trigger.setAttribute("aria-haspopup", "dialog");
    trigger.setAttribute("aria-expanded", "false");

    const iconWrap = document.createElement("span");
    iconWrap.className = "dp-cal-icon";
    iconWrap.setAttribute("aria-hidden", "true");
    iconWrap.innerHTML = calendarIconSVG;

    const valText = document.createElement("span");
    valText.className = "dp-value";

    trigger.appendChild(iconWrap);
    trigger.appendChild(valText);
    wrap.appendChild(trigger);

    let clearBtn = null;
    if (!isRequired) {
      clearBtn = document.createElement("button");
      clearBtn.type = "button";
      clearBtn.className = "dp-clear-btn";
      clearBtn.title = "Xóa ngày đã chọn";
      clearBtn.setAttribute("aria-label", "Xóa ngày");
      clearBtn.textContent = "×";
      wrap.appendChild(clearBtn);
    }

    const popover = document.createElement("div");
    popover.className = "dp-popover";
    popover.hidden = true;
    popover.setAttribute("role", "dialog");
    popover.setAttribute("aria-label", "Chọn ngày");
    wrap.appendChild(popover);

    const now = new Date();
    const initialParsed = parseISO(input.value);
    let viewYear = initialParsed ? initialParsed.year : now.getFullYear();
    let viewMonth = initialParsed ? initialParsed.month : now.getMonth();

    function syncDisplay() {
      const formatted = formatDisplay(input.value);
      if (formatted) {
        valText.textContent = formatted;
        valText.classList.remove("dp-placeholder");
        trigger.classList.add("dp-has-value");
        if (clearBtn) clearBtn.hidden = false;
      } else {
        valText.textContent = "Chọn ngày (DD/MM/YYYY)";
        valText.classList.add("dp-placeholder");
        trigger.classList.remove("dp-has-value");
        if (clearBtn) clearBtn.hidden = true;
      }
    }

    function buildHeader() {
      const header = document.createElement("div");
      header.className = "dp-header";

      const prevBtn = document.createElement("button");
      prevBtn.type = "button";
      prevBtn.className = "dp-nav-btn";
      prevBtn.setAttribute("aria-label", "Tháng trước");
      prevBtn.textContent = "‹";
      prevBtn.addEventListener("click", function () {
        viewMonth--;
        if (viewMonth < 0) {
          viewMonth = 11;
          viewYear--;
        }
        renderCalendar();
      });

      const titleWrap = document.createElement("div");
      titleWrap.className = "dp-title-selects";

      const monthSel = document.createElement("select");
      monthSel.className = "dp-select";
      monthSel.setAttribute("aria-label", "Chọn tháng");
      monthNames.forEach(function (name, idx) {
        const opt = document.createElement("option");
        opt.value = String(idx);
        opt.textContent = name;
        if (idx === viewMonth) opt.selected = true;
        monthSel.appendChild(opt);
      });
      monthSel.addEventListener("change", function () {
        viewMonth = parseInt(monthSel.value, 10);
        renderCalendar();
      });

      const yearSel = document.createElement("select");
      yearSel.className = "dp-select dp-select-year";
      yearSel.setAttribute("aria-label", "Chọn năm");
      const curY = now.getFullYear();
      const minY = Math.min(curY - 5, viewYear - 2);
      const maxY = Math.max(curY + 5, viewYear + 2);
      for (let y = minY; y <= maxY; y++) {
        const opt = document.createElement("option");
        opt.value = String(y);
        opt.textContent = String(y);
        if (y === viewYear) opt.selected = true;
        yearSel.appendChild(opt);
      }
      yearSel.addEventListener("change", function () {
        viewYear = parseInt(yearSel.value, 10);
        renderCalendar();
      });

      titleWrap.appendChild(monthSel);
      titleWrap.appendChild(yearSel);

      const nextBtn = document.createElement("button");
      nextBtn.type = "button";
      nextBtn.className = "dp-nav-btn";
      nextBtn.setAttribute("aria-label", "Tháng sau");
      nextBtn.textContent = "›";
      nextBtn.addEventListener("click", function () {
        viewMonth++;
        if (viewMonth > 11) {
          viewMonth = 0;
          viewYear++;
        }
        renderCalendar();
      });

      header.appendChild(prevBtn);
      header.appendChild(titleWrap);
      header.appendChild(nextBtn);
      return header;
    }

    function buildDaysGrid() {
      const grid = document.createElement("div");
      grid.className = "dp-days";

      const firstDay = new Date(viewYear, viewMonth, 1).getDay();
      const leadingBlanks = (firstDay + 6) % 7;
      const daysInMonth = new Date(viewYear, viewMonth + 1, 0).getDate();
      const prevMonthDays = new Date(viewYear, viewMonth, 0).getDate();

      const selected = parseISO(input.value);
      const todayY = now.getFullYear();
      const todayM = now.getMonth();
      const todayD = now.getDate();

      for (let i = leadingBlanks - 1; i >= 0; i--) {
        const cell = document.createElement("span");
        cell.className = "dp-day dp-day-outside";
        cell.textContent = String(prevMonthDays - i);
        grid.appendChild(cell);
      }

      for (let d = 1; d <= daysInMonth; d++) {
        const dayBtn = document.createElement("button");
        dayBtn.type = "button";
        dayBtn.className = "dp-day";
        dayBtn.textContent = String(d);
        if (viewYear === todayY && viewMonth === todayM && d === todayD) {
          dayBtn.classList.add("dp-day-today");
        }
        if (selected && selected.year === viewYear && selected.month === viewMonth && selected.day === d) {
          dayBtn.classList.add("dp-day-selected");
        }
        dayBtn.addEventListener("click", function () {
          input.value = toISO(viewYear, viewMonth, d);
          syncDisplay();
          closeActive();
        });
        grid.appendChild(dayBtn);
      }

      return grid;
    }

    function buildFooter() {
      const footer = document.createElement("div");
      footer.className = "dp-footer";

      const todayBtn = document.createElement("button");
      todayBtn.type = "button";
      todayBtn.className = "dp-foot-btn dp-foot-primary";
      todayBtn.textContent = "Hôm nay";
      todayBtn.addEventListener("click", function () {
        viewYear = now.getFullYear();
        viewMonth = now.getMonth();
        input.value = toISO(viewYear, viewMonth, now.getDate());
        syncDisplay();
        closeActive();
      });
      footer.appendChild(todayBtn);

      if (!isRequired) {
        const clearFootBtn = document.createElement("button");
        clearFootBtn.type = "button";
        clearFootBtn.className = "dp-foot-btn";
        clearFootBtn.textContent = "Xóa";
        clearFootBtn.addEventListener("click", function () {
          input.value = "";
          syncDisplay();
          closeActive();
        });
        footer.appendChild(clearFootBtn);
      }
      return footer;
    }

    function renderCalendar() {
      popover.textContent = "";
      popover.appendChild(buildHeader());

      const wkRow = document.createElement("div");
      wkRow.className = "dp-weekdays";
      weekdays.forEach(function (wk) {
        const span = document.createElement("span");
        span.textContent = wk;
        wkRow.appendChild(span);
      });
      popover.appendChild(wkRow);
      popover.appendChild(buildDaysGrid());
      popover.appendChild(buildFooter());
    }

    trigger.addEventListener("click", function () {
      const isOpen = !popover.hidden;
      closeActive();
      if (!isOpen) {
        const cur = parseISO(input.value);
        if (cur) {
          viewYear = cur.year;
          viewMonth = cur.month;
        }
        renderCalendar();
        popover.hidden = false;
        trigger.setAttribute("aria-expanded", "true");
        wrap.classList.add("dp-open");
        openPopover = { popover: popover, trigger: trigger, wrap: wrap };
      }
    });

    if (clearBtn) {
      clearBtn.addEventListener("click", function (e) {
        e.stopPropagation();
        input.value = "";
        syncDisplay();
        closeActive();
      });
    }

    if (input.id) {
      const lbl = document.querySelector('label[for="' + input.id + '"]');
      if (lbl) {
        lbl.addEventListener("click", function (e) {
          e.preventDefault();
          trigger.click();
        });
      }
    }

    syncDisplay();
  }

  inputs.forEach(enhanceDateInput);

  document.addEventListener("click", function (e) {
    if (openPopover && !openPopover.wrap.contains(e.target)) {
      closeActive();
    }
  });

  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && openPopover) {
      closeActive();
    }
  });
})();
