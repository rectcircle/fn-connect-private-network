// Native Cloudflare entry presentation. Selection, scoring and apply policy
// stay in Go.
struct EntryHistoryDisplayRow {
  std::wstring time, outcome, reason, detail;
};
struct EntryWindowState {
  std::vector<SettingsPlacement> placements;
  UINT dpi = 0;
  HFONT font{}, headingFont{};
  HWND window{}, mode{}, family{}, prefix{}, address{}, action{}, progress{},
      history{}, results{};
  JsonObject snapshot{}, report{}, progressView{};
  std::vector<EntryHistoryDisplayRow> historyRows;
  bool busy = false, rendering = false, dirty = false, measuring = false;
  bool suppressBackgroundProgress = false;
  bool loadingSnapshot = false;
  std::wstring pendingMode;
  HANDLE cancel = CreateEventW(nullptr, TRUE, FALSE, nullptr);
  std::mutex mutex;
  std::wstring pendingKind, pendingValue, pendingError;
  ~EntryWindowState() {
    CloseHandle(cancel);
    if (font) DeleteObject(font);
    if (headingFont) DeleteObject(headingFont);
  }
};
constexpr UINT kEntryUpdate = WM_APP + 110;
constexpr int kEntryMode = 9201, kEntryFamily = 9202, kEntryPrefix = 9203,
              kEntryAddress = 9204, kEntryOptimize = 9205, kEntryApply = 9206;
void EntryRequest(const std::shared_ptr<EntryWindowState> &, std::wstring,
                  const JsonObject &, std::wstring);
void EntryLayout(const std::shared_ptr<EntryWindowState> &);
void EntryUpdateProgress(const std::shared_ptr<EntryWindowState> &, const JsonObject &);
std::wstring EntryMetric(const JsonObject &row, bool measurementStatus = true,
                         std::wstring text = {}) {
  if (measurementStatus) text = JsonString(row, L"ip");
  auto append = [&](const std::wstring &value) {
    if (value.empty()) return;
    if (!text.empty()) text += L" · ";
    text += value;
  };
  auto location = JsonString(row, L"location");
  append(location);
  for (auto field : {L"downloadMbps", L"uploadMbps"}) {
    auto v = row.TryLookup(field);
    if (v && v.ValueType() == JsonValueType::Number) {
      wchar_t number[64]{};
      swprintf_s(number, L"%.2f Mbps", v.GetNumber());
      append(std::wstring(field == std::wstring(L"downloadMbps") ? L("下载")
                                                                  : L("上传")) +
              L" " + number);
    }
  }
  if (measurementStatus) append(JsonString(row, L"status"));
  return text;
}
std::wstring EntryHistoryTime(const std::wstring &timestamp) {
  SYSTEMTIME utc{}, local{};
  if (swscanf_s(timestamp.c_str(), L"%hu-%hu-%huT%hu:%hu:%hu",
                &utc.wYear, &utc.wMonth, &utc.wDay, &utc.wHour,
                &utc.wMinute, &utc.wSecond) != 6 ||
      timestamp.back() != L'Z' || !SystemTimeToTzSpecificLocalTime(nullptr, &utc, &local))
    return timestamp;
  wchar_t label[32]{};
  swprintf_s(label, L"%04d/%02d/%02d %02d:%02d:%02d", local.wYear, local.wMonth,
             local.wDay, local.wHour, local.wMinute, local.wSecond);
  return label;
}
void EntryOptions(HWND control, const JsonArray &rows,
                  const std::wstring &selected) {
  SendMessageW(control, CB_RESETCONTENT, 0, 0);
  int index = 0;
  for (auto item : rows) {
    auto text = item.GetString();
    auto display = L(std::wstring(text));
    SendMessageW(control, CB_ADDSTRING, 0,
                 reinterpret_cast<LPARAM>(display.c_str()));
    if (text == selected)
      SendMessageW(control, CB_SETCURSEL, index, 0);
    index++;
  }
}
JsonObject EntryDraft(const std::shared_ptr<EntryWindowState> &s) {
  JsonObject d;
  d.Insert(L"family",
           JsonValue::CreateStringValue(
               SendMessageW(s->family, CB_GETCURSEL, 0, 0) == 1 ? L"6" : L"4"));
  d.Insert(L"prefix", JsonValue::CreateStringValue(GetText(s->prefix)));
  d.Insert(L"suffix", JsonValue::CreateStringValue(GetText(s->address)));
  return d;
}
void EntryRender(const std::shared_ptr<EntryWindowState> &s,
                 const JsonObject &result) {
  s->snapshot = result;
  s->rendering = true;
  auto c = result.GetNamedObject(L"controls", JsonObject{});
  auto selection = c.GetNamedObject(L"selection", JsonObject{});
  auto editor = c.GetNamedObject(L"editor", JsonObject{});
  EntryOptions(s->mode, selection.GetNamedArray(L"titles", JsonArray{}), L"");
  SendMessageW(s->mode, CB_SETCURSEL,
               static_cast<WPARAM>(selection.GetNamedNumber(L"index", 0)), 0);
  EntryOptions(s->family, c.GetNamedArray(L"familyTitles", JsonArray{}), L"");
  if (JsonBool(editor, L"pending")) {
    auto placeholder = L(JsonString(editor, L"placeholder"));
    SendMessageW(s->family, CB_ADDSTRING, 0,
                 reinterpret_cast<LPARAM>(placeholder.c_str()));
    SendMessageW(s->family, CB_SETCURSEL, 2, 0);
  } else {
    SendMessageW(s->family, CB_SETCURSEL,
                 JsonString(editor, L"family") == L"6" ? 1 : 0, 0);
  }
  EntryOptions(s->prefix, editor.GetNamedArray(L"prefixes", JsonArray{}),
               JsonString(editor, L"prefix"));
  SetWindowTextW(s->address, JsonString(editor, L"suffix").c_str());
  SetWindowTextW(GetDlgItem(s->window, 9212), (JsonString(editor, L"fixed") +
                                               JsonString(editor, L"separator"))
                                                  .c_str());
  auto placeholder = L(JsonString(editor, L"placeholder"));
  SendMessageW(s->address, EM_SETCUEBANNER, TRUE,
               reinterpret_cast<LPARAM>(placeholder.c_str()));
  bool editable = JsonBool(c, L"editable");
  SettingsVisible(GetDlgItem(s->window, 9215), editable);
  for (auto control : {s->family, s->prefix, s->address})
    EnableWindow(control, editable && !s->busy);
  EnableWindow(s->mode, !s->busy && JsonBool(c.GetNamedObject(L"selection",
                                                              JsonObject{}),
                                             L"available"));
  ShowWindow(s->action, JsonString(c,L"action").empty() ? SW_HIDE : SW_SHOW);
  EnableWindow(s->action, !s->busy || s->measuring);
  SetWindowTextW(s->action, (s->measuring ? std::wstring(L("取消入口测试"))
                                          : JsonString(c, L"action"))
                                .c_str());
  std::wstring status = JsonString(c, L"status");
  auto metric = c.GetNamedObject(L"current", JsonObject{});
  if (metric.Size())
    status = EntryMetric(metric);
  SetWindowTextW(GetDlgItem(s->window, 9210), status.c_str());
  SetWindowTextW(GetDlgItem(s->window, 9211),
                 JsonString(selection, L"description").c_str());
  s->historyRows.clear();
  auto records = c.GetNamedArray(L"history", JsonArray{});
  for (int i = static_cast<int>(records.Size()) - 1; i >= 0; i--) {
    auto row = records.GetObjectAt(i);
    s->historyRows.push_back({
        EntryHistoryTime(JsonString(row, L"at")), L(JsonString(row, L"outcome")),
        L(JsonString(row, L"reason")),
        EntryMetric(row.GetNamedObject(L"metrics", JsonObject{}), false,
                    JsonString(row, L"transition"))});
  }
  InvalidateRect(s->history, nullptr, FALSE);
  s->dirty = false;
  s->rendering = false;
  auto view = c.GetNamedObject(L"progress", JsonObject{});
  if (!view.Size()) s->suppressBackgroundProgress = false;
  if (!s->report.Size())
    EntryUpdateProgress(s, s->suppressBackgroundProgress ? JsonObject{} : view);
}
void EntryRequest(const std::shared_ptr<EntryWindowState> &s,
                  std::wstring method, const JsonObject &input,
                  std::wstring kind) {
  if (s->busy)
    return;
  s->busy = true;
  s->loadingSnapshot = kind == L"load";
  auto raw = std::wstring(input.Stringify());
  ResetEvent(s->cancel);
  StartWorker([s, method, raw, kind] {
    std::wstring value, error;
    try {
      SettingsWorkerApartment apartment;
      auto params = JsonObject::Parse(raw);
      JsonObject localView;
      localView.Insert(L"localOnly", JsonValue::CreateBooleanValue(true));
      auto reply = CallIpc(method.c_str(), kind == L"load" ? &localView : &params, {}, s->cancel);
      if (kind == L"mode-load")
        reply = CallIpc(L"cloudflare-entry", &localView, {}, s->cancel);
      value = reply.GetNamedObject(L"result").Stringify().c_str();
    } catch (const winrt::hresult_error &e) {
      if (WaitForSingleObject(s->cancel, 0) != WAIT_OBJECT_0)
        error = e.message().c_str();
    } catch (const std::exception &) {
      error = L("操作失败，请重试或查看诊断详情。");
    }
    std::lock_guard lock(s->mutex);
    s->pendingKind = kind;
    s->pendingValue = value;
    s->pendingError = error;
    if (s->window)
      PostMessageW(s->window, kEntryUpdate, 0, 0);
  });
}
void EntryChangeMode(const std::shared_ptr<EntryWindowState> &s, const std::wstring &mode) {
  auto controls = s->snapshot.GetNamedObject(L"controls", JsonObject{});
  auto selection = controls.GetNamedObject(L"selection", JsonObject{});
  if (JsonString(selection, L"mode") == mode) return;
  for (auto control : {s->mode, s->family, s->prefix, s->address, s->action})
    EnableWindow(control, FALSE);
  JsonObject request;
  request.Insert(L"fnId", JsonValue::CreateStringValue(JsonString(s->snapshot, L"fnId")));
  request.Insert(L"mode", JsonValue::CreateStringValue(mode));
  EntryRequest(s, L"entry-selection", request, L"mode-load");
}
void EntryApplyAvailability(const std::shared_ptr<EntryWindowState> &s) {
  auto i = SendMessageW(s->results, LB_GETCURSEL, 0, 0);
  auto rows = s->report.GetNamedObject(L"view", JsonObject{})
                  .GetNamedArray(L"rows", JsonArray{});
  bool enabled =
      i >= 0 && i < static_cast<int>(rows.Size()) &&
      !JsonBool(s->report, L"applyBlocked") &&
      JsonBool(rows.GetObjectAt(static_cast<uint32_t>(i)), L"eligible");
  EnableWindow(GetDlgItem(s->window, kEntryApply), enabled);
}
void EntryClearMeasurement(const std::shared_ptr<EntryWindowState> &s) {
  s->report = JsonObject{};
  SendMessageW(s->results, LB_RESETCONTENT, 0, 0);
  EntryUpdateProgress(s, JsonObject{});
  EntryApplyAvailability(s);
  EntryLayout(s);
}
void EntryCancelMeasurement(const std::shared_ptr<EntryWindowState> &s) {
  if (!s->measuring) return;
  SetEvent(s->cancel);
  s->suppressBackgroundProgress = true;
  EnableWindow(s->action, FALSE);
  EntryClearMeasurement(s);
}
void EntryStream(const std::shared_ptr<EntryWindowState> &s,
                 const std::wstring &method, bool review) {
  s->busy = true;
  s->measuring = true;
  EntryClearMeasurement(s);
  for (auto control : {s->mode, s->family, s->prefix, s->address})
    EnableWindow(control, FALSE);
  ResetEvent(s->cancel);
  SetWindowTextW(s->action, L("取消入口测试"));
  StartWorker([s, method, review] {
    std::wstring final, error;
    try {
      SettingsWorkerApartment apartment;
      CallIpc(
          method.c_str(), nullptr,
          [s, &final](const JsonObject &result) {
            final = result.Stringify().c_str();
            {
              std::lock_guard lock(s->mutex);
              s->pendingKind = L"progress";
              s->pendingValue = final;
              if (s->window)
                PostMessageW(s->window, kEntryUpdate, 0, 0);
            }
            return JsonString(result, L"stage") == L"completed";
          },
          s->cancel);
    } catch (const winrt::hresult_error &e) {
      if (WaitForSingleObject(s->cancel, 0) != WAIT_OBJECT_0)
        error = e.message().c_str();
    } catch (const std::exception &) {
      error = L("操作失败，请重试或查看诊断详情。");
    }
    std::lock_guard lock(s->mutex);
    s->pendingKind =
        review && error.empty() && !final.empty() &&
                WaitForSingleObject(s->cancel, 0) != WAIT_OBJECT_0
            ? L"review"
            : L"finished";
    s->pendingValue = final;
    s->pendingError = error;
    if (s->window)
      PostMessageW(s->window, kEntryUpdate, 0, 0);
  });
}
int EntryHistoryLayout(const EntryWindowState &s, HDC dc, int width, bool paint) {
  auto scale = [&](int value) { return SettingsScale(s.window, value); };
  auto previous = SelectObject(dc, s.font);
  const auto secondary = GetSysColor(COLOR_GRAYTEXT);
  const auto line = g_highContrast ? secondary : RGB(224, 227, 232);
  int y = scale(4);
  int x = 0;
  int lineHeight = 0;
  auto write = [&](const std::wstring &text, HFONT font, COLORREF color) {
    if (text.empty()) return;
    SelectObject(dc, font);
    SIZE size{};
    GetTextExtentPoint32W(dc, text.c_str(), static_cast<int>(text.size()), &size);
    if (x && x + size.cx > width) {
      y += lineHeight + scale(4);
      x = lineHeight = 0;
    }
    RECT measured{0, 0, std::min(width - x, static_cast<int>(size.cx)), 0};
    constexpr UINT flags = DT_WORDBREAK | DT_NOPREFIX;
    DrawTextW(dc, text.c_str(), -1, &measured, flags | DT_CALCRECT);
    if (paint) {
      RECT bounds{x, y, width, y + measured.bottom};
      SetTextColor(dc, color);
      DrawTextW(dc, text.c_str(), -1, &bounds, flags);
    }
    x += static_cast<int>(size.cx) + scale(12);
    lineHeight = std::max(lineHeight, static_cast<int>(measured.bottom));
  };
  for (const auto &row : s.historyRows) {
    if (&row != &s.historyRows.front()) {
      if (paint) {
        RECT divider{0, y, width, y + scale(1)};
        SetDCBrushColor(dc, line);
        FillRect(dc, &divider, reinterpret_cast<HBRUSH>(GetStockObject(DC_BRUSH)));
      }
      y += scale(10);
    }
    write(row.time, s.font, secondary);
    write(row.outcome, s.headingFont, SettingsTextColor());
    write(row.reason, s.font, secondary);
    y += lineHeight;
    x = lineHeight = 0;
    if (!row.detail.empty()) {
      y += scale(4);
      write(row.detail, s.font, secondary);
      y += lineHeight;
      x = lineHeight = 0;
    }
    y += scale(10);
  }
  SelectObject(dc, previous);
  return y;
}
int EntryProgressLayout(const EntryWindowState &s, HDC dc, int width, bool paint) {
  auto scale = [&](int n) { return SettingsScale(s.window, n); };
  const int padding = scale(14), right = width - padding;
  if (right <= padding) return scale(64);
  const auto normal = SettingsTextColor(), muted = GetSysColor(COLOR_GRAYTEXT);
  const auto accent = g_highContrast ? GetSysColor(COLOR_HOTLIGHT) : RGB(0, 105, 210);
  auto previous = SelectObject(dc, s.font);
  int y = padding;
  auto write = [&](const std::wstring &text, int x, int end, int top, COLORREF color, UINT flags) {
    if (text.empty() || x >= end) return 0;
    RECT rect{x, top, end, top};
    DrawTextW(dc, text.c_str(), -1, &rect, DT_CALCRECT | flags | DT_NOPREFIX);
    if (paint) {
      rect.right = end;
      SetTextColor(dc, color);
      DrawTextW(dc, text.c_str(), -1, &rect, flags | DT_NOPREFIX);
    }
    return static_cast<int>(rect.bottom) - top;
  };
  int x = padding;
  for (auto item : s.progressView.GetNamedArray(L"steps", JsonArray{})) {
    auto step = item.GetObject();
    auto state = JsonString(step, L"state");
    bool active = state == L"running", complete = state == L"complete";
    bool failed = state == L"failed";
    auto label = std::wstring(complete ? L"✓ " : active ? L"◉ " : failed ? L"⚠ " : L"○ ") +
                 L(JsonString(step, L"label"));
    SelectObject(dc, active ? s.headingFont : s.font);
    SIZE size{};
    GetTextExtentPoint32W(dc, label.c_str(), static_cast<int>(label.size()), &size);
    if (x != padding && x + size.cx > right) {
      x = padding;
      y += scale(24);
    }
    write(label, x, right, y, active ? accent : complete || failed ? normal : muted, DT_SINGLELINE);
    x += static_cast<int>(size.cx) + scale(16);
  }
  SelectObject(dc, s.font);
  y += scale(32);
  y += write(L(JsonString(s.progressView, L"scope")), padding, right, y, muted, DT_WORDBREAK);
  y += scale(8);
  y += write(L(JsonString(s.progressView, L"summary")), padding, right, y, normal, DT_WORDBREAK);
  auto rows = s.report.Size() ? JsonArray{} : s.progressView.GetNamedArray(L"rows", JsonArray{});
  if (rows.Size()) {
    y += scale(12);
    const int available = right - padding;
    const int columns[]{padding, padding + available * 44 / 100,
                        padding + available * 62 / 100, padding + available * 80 / 100, right};
    auto row = [&](const std::array<std::wstring, 4> &cells, COLORREF color) {
      int height = 0;
      for (int i = 0; i < 4; ++i)
        height = std::max(height, write(cells[i], columns[i], columns[i + 1] - scale(4),
                                       y, color, DT_SINGLELINE | DT_END_ELLIPSIS));
      y += height + scale(8);
    };
    SelectObject(dc, s.headingFont);
    row({L("测试目标"), L("下载"), L("上传"), L("状态")}, muted);
    SelectObject(dc, s.font);
    for (auto item : rows) {
      auto data = item.GetObject();
      auto target = JsonString(data, L"ip");
      auto family = JsonString(data, L"family");
      if (family == L"4" || family == L"6") target = L"IPv" + family + L" · " + target;
      auto location = JsonString(data, L"location");
      if (!location.empty()) target += L" · " + location;
      auto rate = [&](const wchar_t *key) {
        if (!data.HasKey(key)) return std::wstring(L"—");
        wchar_t value[32]{};
        swprintf_s(value, L"%.2f Mbps", SettingsNumber(data, key));
        return std::wstring(value);
      };
      auto status = L(JsonString(data, L"status"));
      auto elapsed = SettingsNumber(data, L"elapsedMs");
      if (elapsed > 0 && JsonString(data, L"state") == L"running") {
        wchar_t duration[32]{};
        swprintf_s(duration, L" · %.1f s", elapsed / 1000);
        status += duration;
      }
      row({target, rate(L"downloadMbps"), rate(L"uploadMbps"), status}, normal);
    }
  }
  SelectObject(dc, previous);
  return y + padding;
}
void EntryUpdateProgress(const std::shared_ptr<EntryWindowState> &s, const JsonObject &view) {
  if (s->progressView.Stringify() == view.Stringify()) return;
  s->progressView = view;
  InvalidateRect(s->progress, nullptr, FALSE);
}
void EntryLayout(const std::shared_ptr<EntryWindowState> &s) {
  RECT client{};
  GetClientRect(s->window, &client);
  int width = client.right;
  auto dpi = GetDpiForWindow(s->window);
  auto oldFont = s->font;
  auto oldHeading = s->headingFont;
  auto scale = [&](int value) { return SettingsScale(s->window, value); };
  if (s->dpi != dpi || !s->font) {
    s->dpi = dpi;
    auto makeFont = [&](int size, int weight) {
      return CreateFontW(-scale(size), 0, 0, 0, weight, FALSE, FALSE, FALSE,
                         DEFAULT_CHARSET, OUT_DEFAULT_PRECIS, CLIP_DEFAULT_PRECIS,
                         CLEARTYPE_QUALITY, DEFAULT_PITCH, L"Segoe UI");
    };
    s->font = makeFont(14, FW_NORMAL);
    s->headingFont = makeFont(14, FW_SEMIBOLD);
  }
  auto dc = GetDC(s->window);
  auto previous = SelectObject(dc, s->font);
  auto rows = SendMessageW(s->results, LB_GETCOUNT, 0, 0);
  const bool action = (GetWindowLongW(s->action, GWL_STYLE) & WS_VISIBLE) != 0;
  const bool history = !s->historyRows.empty();
  const bool addressHint = (GetWindowLongW(GetDlgItem(s->window, 9215), GWL_STYLE) & WS_VISIBLE) != 0;
  const int modeTop = scale(addressHint ? 158 : 132);
  int bottom = modeTop + scale(36);
  for (const auto &item : s->placements) {
    const int id = GetDlgCtrlID(item.window);
    const bool heading = id == 9214;
    int x = scale(item.x), y = scale(item.y), w = scale(item.width), h = scale(item.height);
    if (item.width >= 420)
      w = std::max(0, width - x - scale(20));
    if (oldFont != s->font)
      SendMessageW(item.window, WM_SETFONT,
                   reinterpret_cast<WPARAM>(heading ? s->headingFont : s->font), TRUE);
    if (item.y == 132 && id == 9215 && !addressHint) continue;
    if (item.y == 158) y = modeTop;
    if (id == 9211) {
      auto content = GetText(item.window);
      SettingsVisible(item.window, !content.empty());
      if (content.empty()) continue;
      RECT text{0, 0, w, 0};
      DrawTextW(dc, content.c_str(), -1, &text, DT_CALCRECT | DT_WORDBREAK | DT_NOPREFIX);
      y = modeTop + scale(3);
      h = std::max(scale(20), static_cast<int>(text.bottom));
      bottom = std::max(bottom, y + h + scale(8));
    } else if (item.y >= 200) {
      auto content = GetText(item.window);
      if (item.window == s->history) {
        SettingsVisible(item.window, history);
        if (!history) continue;
        h = EntryHistoryLayout(*s, dc, w, false);
      } else if (item.window == s->progress) {
        SettingsVisible(item.window, s->progressView.Size() != 0);
        if (!s->progressView.Size()) continue;
        h = EntryProgressLayout(*s, dc, w, false);
      } else if (id == 9210) {
        SettingsVisible(item.window, !content.empty());
        if (content.empty()) continue;
        RECT text{0, 0, w, 0};
        DrawTextW(dc, content.c_str(), -1, &text, DT_CALCRECT | DT_WORDBREAK | DT_NOPREFIX);
        h = std::max(scale(20), static_cast<int>(text.bottom));
      } else if (id == 9214 || (item.y >= 460 && item.y < 610)) {
        bool visible = id == 9214 ? history : rows > 0;
        SettingsVisible(item.window, visible);
        if (!visible) continue;
      } else if (item.window == s->action && !action) {
        continue;
      }
      if (item.window == s->results)
        h = static_cast<int>(rows * SendMessageW(s->results, LB_GETITEMHEIGHT, 0, 0)) + scale(6);
      y = bottom;
      if (id == 9207) y -= h + scale(8);
      else bottom += h + scale(8);
    }
    RECT bounds{};
    GetWindowRect(item.window, &bounds);
    MapWindowPoints(nullptr, s->window, reinterpret_cast<POINT *>(&bounds), 2);
    if (bounds.left != x || bounds.top != y || bounds.right - bounds.left != w ||
        (item.window != s->family && item.window != s->prefix && item.window != s->mode &&
         bounds.bottom - bounds.top != h))
      SetWindowPos(item.window, nullptr, x, y, w, h, SWP_NOZORDER | SWP_NOACTIVATE);
  }
  SelectObject(dc, previous);
  ReleaseDC(s->window, dc);
  if (oldFont && oldFont != s->font) DeleteObject(oldFont);
  if (oldHeading && oldHeading != s->headingFont) DeleteObject(oldHeading);
  SendMessageW(GetParent(s->window), kEntryHeightChanged,
               MulDiv(bottom + scale(12), 96, dpi), 0);
}
LRESULT CALLBACK EntryWindowProc(HWND window, UINT message, WPARAM wParam,
                                 LPARAM lParam) {
  auto holder = reinterpret_cast<std::shared_ptr<EntryWindowState> *>(
      GetWindowLongPtrW(window, GWLP_USERDATA));
  if (message == WM_CREATE) {
    auto cs = reinterpret_cast<CREATESTRUCTW *>(lParam);
    holder = new std::shared_ptr<EntryWindowState>(
        *static_cast<std::shared_ptr<EntryWindowState> *>(cs->lpCreateParams));
    SetWindowLongPtrW(window, GWLP_USERDATA,
                      reinterpret_cast<LONG_PTR>(holder));
    (*holder)->window = window;
  }
  if (!holder)
    return DefWindowProcW(window, message, wParam, lParam);
  auto s = *holder;
  switch (message) {
  case WM_CREATE: {
    auto control = [window, s](const wchar_t *klass, const wchar_t *text,
                               DWORD style, int id, int x, int y, int width,
                               int height) {
      auto h = CreateWindowExW(
          0, klass, text, WS_CHILD | WS_VISIBLE | style, x, y, width, height,
          window, reinterpret_cast<HMENU>(static_cast<INT_PTR>(id)),
          GetModuleHandleW(nullptr), nullptr);
      SetWindowSubclass(h, SettingsControlProc, 1, 0);
      s->placements.push_back({h, x, y, width, height});
      return h;
    };
    control(L"STATIC", L("IP 版本"), 0, 0, 20, 20, 90, 24);
    s->family = control(WC_COMBOBOXW, L"", CBS_DROPDOWNLIST | WS_TABSTOP,
                        kEntryFamily, 120, 16, 260, 180);
    control(L"STATIC", L("网段"), 0, 0, 20, 60, 90, 24);
    s->prefix = control(WC_COMBOBOXW, L"", CBS_DROPDOWNLIST | WS_TABSTOP,
                        kEntryPrefix, 120, 56, 260, 200);
    control(L"STATIC", L("入口 IP"), 0, 0, 20, 100, 90, 24);
    control(L"STATIC", L"", 0, 9212, 120, 100, 85, 24);
    s->address = control(L"EDIT", L"", WS_BORDER | WS_TABSTOP | ES_AUTOHSCROLL,
                         kEntryAddress, 210, 96, 210, 28);
    control(L"STATIC", L("填写地址后缀或粘贴完整 IP"), 0, 9215, 120, 132, 300, 22);
    control(L"STATIC", L("入口选择"), 0, 0, 20, 158, 90, 24);
    s->mode = control(WC_COMBOBOXW, L"", CBS_DROPDOWNLIST | WS_TABSTOP,
                      kEntryMode, 120, 158, 170, 200);
    control(L"STATIC", L"", SS_NOPREFIX, 9211, 302, 158, 580, 20);
    s->action = control(L"BUTTON", L("触发选择"), BS_PUSHBUTTON | WS_TABSTOP,
                        kEntryOptimize, 20, 245, 120, 32);
    control(L"STATIC", L"", SS_NOPREFIX, 9210, 20, 285, 680, 20);
    s->progress = control(L"STATIC", L"", SS_OWNERDRAW, 9213, 20, 330, 680, 20);
    s->results = control(L"LISTBOX", L"",
                         LBS_NOTIFY | LBS_NOINTEGRALHEIGHT | WS_BORDER | WS_TABSTOP, 9209,
                         20, 460, 680, 100);
    control(L"BUTTON", L("应用所选入口"), BS_PUSHBUTTON | WS_TABSTOP,
            kEntryApply, 20, 565, 180, 32);
    control(L"BUTTON", L("保留当前配置"), BS_PUSHBUTTON | WS_TABSTOP, 9207, 220,
            565, 180, 32);
    control(L"STATIC", L("最近入口记录"), SS_NOPREFIX, 9214, 20, 610, 680, 22);
    s->history = control(L"STATIC", L"", SS_OWNERDRAW, 9216, 20, 640, 680, 20);
    SettingsVisible(GetDlgItem(window, 9215), false);
    EntryLayout(s);
    EntryApplyAvailability(s);
#ifndef FNCPN_NATIVE_TEST
    SetTimer(window, 1, 2000, nullptr);
    EntryRequest(s, L"cloudflare-entry", JsonObject{}, L"load");
#endif
    return 0;
  }
  case WM_SIZE:
    EntryLayout(s);
    return 0;
  case WM_DPICHANGED_AFTERPARENT:
    EntryLayout(s);
    return 0;
  case WM_MOUSEWHEEL:
    return SendMessageW(GetParent(window), message, wParam, lParam);
  case WM_DRAWITEM: {
    auto item = reinterpret_cast<DRAWITEMSTRUCT *>(lParam);
    if (item->hwndItem == s->progress) {
      const auto width = item->rcItem.right, height = item->rcItem.bottom;
      HDC buffer = CreateCompatibleDC(item->hDC);
      HBITMAP bitmap = buffer ? CreateCompatibleBitmap(item->hDC, width, height) : nullptr;
      auto oldBitmap = bitmap ? SelectObject(buffer, bitmap) : nullptr;
      HDC dc = bitmap ? buffer : item->hDC;
      FillRect(dc, &item->rcItem, GetSysColorBrush(COLOR_WINDOW));
      auto fill = CreateSolidBrush(g_highContrast ? GetSysColor(COLOR_WINDOW) : RGB(246, 247, 249));
      auto outline = CreatePen(PS_SOLID, 1, g_highContrast ? SettingsTextColor() : RGB(218, 223, 230));
      auto oldFill = SelectObject(dc, fill), oldOutline = SelectObject(dc, outline);
      const int radius = SettingsScale(window, 12);
      RoundRect(dc, 0, 0, width, height, radius, radius);
      SelectObject(dc, oldFill);
      SelectObject(dc, oldOutline);
      DeleteObject(fill);
      DeleteObject(outline);
      SetBkMode(dc, TRANSPARENT);
      EntryProgressLayout(*s, dc, width, true);
      if (bitmap) {
        BitBlt(item->hDC, 0, 0, width, height, buffer, 0, 0, SRCCOPY);
        SelectObject(buffer, oldBitmap);
        DeleteObject(bitmap);
      }
      if (buffer) DeleteDC(buffer);
      return TRUE;
    }
    if (item->hwndItem != s->history) break;
    FillRect(item->hDC, &item->rcItem, GetSysColorBrush(COLOR_WINDOW));
    auto saved = SaveDC(item->hDC);
    SetBkMode(item->hDC, TRANSPARENT);
    EntryHistoryLayout(*s, item->hDC, item->rcItem.right, true);
    RestoreDC(item->hDC, saved);
    return TRUE;
  }
  case WM_CTLCOLORSTATIC: {
    auto dc = reinterpret_cast<HDC>(wParam);
    SetBkColor(dc, GetSysColor(COLOR_WINDOW));
    auto control = reinterpret_cast<HWND>(lParam);
    auto id = GetDlgCtrlID(control);
    SetTextColor(dc, id == 9210 || id == 9211 || id == 9215 || !IsWindowEnabled(control)
                         ? GetSysColor(COLOR_GRAYTEXT) : SettingsTextColor());
    return reinterpret_cast<LRESULT>(GetSysColorBrush(COLOR_WINDOW));
  }
  case kEntryInteractionBusy:
    return s->measuring || s->report.Size();
  case WM_TIMER:
    if (IsWindowVisible(window) && !s->busy && !s->dirty && !s->report.Size() && !SendMessageW(s->mode, CB_GETDROPPEDSTATE, 0, 0))
      EntryRequest(s, L"cloudflare-entry", JsonObject{}, L"load");
    return 0;
  case WM_COMMAND: {
    int id = LOWORD(wParam), event = HIWORD(wParam);
    if (id == IDCANCEL) {
      EntryCancelMeasurement(s);
      return 0;
    }
    if (id == IDOK && GetFocus() == s->address) {
      SetFocus(s->action);
      return 0;
    }
    if (s->rendering)
      return 0;
    if (id == kEntryOptimize && s->measuring) {
      EntryCancelMeasurement(s);
      return 0;
    }
    if (id == kEntryMode && event == CBN_SELCHANGE) {
      constexpr std::array modes{L"auto", L"performance", L"saving", L"manual", L"dns"};
      auto i = SendMessageW(s->mode, CB_GETCURSEL, 0, 0);
      if (i >= 0 && i < static_cast<LRESULT>(modes.size())) {
        if (s->loadingSnapshot) s->pendingMode = modes[i];
        else if (!s->busy) EntryChangeMode(s, modes[i]);
      }
      return 0;
    }
    if (s->busy)
      return 0;
    JsonObject in;
    in.Insert(L"fnId",
              JsonValue::CreateStringValue(JsonString(s->snapshot, L"fnId")));
    if (id == kEntryFamily && event == CBN_SELCHANGE) {
      s->dirty = true;
      JsonObject draft;
      draft.Insert(
          L"family",
          JsonValue::CreateStringValue(
              SendMessageW(s->family, CB_GETCURSEL, 0, 0) == 1 ? L"6" : L"4"));
      EntryRequest(s, L"cloudflare-address", draft, L"address");
      return 0;
    }
    if (id == kEntryPrefix && event == CBN_SELCHANGE) {
      s->dirty = true;
      auto draft = EntryDraft(s);
      draft.Insert(L"suffix", JsonValue::CreateStringValue(L""));
      EntryRequest(s, L"cloudflare-address", draft, L"address");
      return 0;
    }
    if (id == kEntryAddress && event == EN_CHANGE) {
      s->dirty = true;
      return 0;
    }
    if (id == kEntryAddress && event == EN_KILLFOCUS && s->dirty) {
      in.Insert(L"address", EntryDraft(s).as<IJsonValue>());
      EntryRequest(s, L"prepare-cloudflare-entry", in, L"edit-preview");
      return 0;
    }
    if (id == kEntryOptimize) {
      auto settings = reinterpret_cast<std::shared_ptr<NativeSettingsState> *>(
          GetWindowLongPtrW(GetParent(window), GWLP_USERDATA));
      if (JsonString(s->snapshot, L"fnId").empty() ||
          (settings && ((*settings)->active || (*settings)->workerRunning))) return 0;
      in = JsonObject{};
      in.Insert(L"kind", JsonValue::CreateStringValue(L"entry"));
      EntryRequest(s, L"measurement-preview", in, L"measure-preview");
      return 0;
    }
    if (id == 9207) {
      EntryClearMeasurement(s);
      return 0;
    }
    if (id == 9209 && event == LBN_SELCHANGE) {
      EntryApplyAvailability(s);
      return 0;
    }
    if (id == 9209 && event == LBN_DBLCLK) {
      auto i = SendMessageW(s->results, LB_GETCURSEL, 0, 0);
      auto rows = s->report.GetNamedObject(L"view", JsonObject{})
                      .GetNamedArray(L"rows", JsonArray{});
      if (i >= 0 && i < static_cast<int>(rows.Size())) {
        auto detail =
            JsonString(rows.GetObjectAt(static_cast<uint32_t>(i)), L"detail");
        if (!detail.empty())
          MessageBoxW(GetAncestor(window, GA_ROOT), detail.c_str(), L("详细信息"),
                      MB_OK | MB_ICONINFORMATION);
      }
      return 0;
    }
    if (id == kEntryApply) {
      auto i = SendMessageW(s->results, LB_GETCURSEL, 0, 0);
      auto rows = s->report.GetNamedObject(L"view", JsonObject{})
                      .GetNamedArray(L"rows", JsonArray{});
      if (i >= 0 && i < static_cast<int>(rows.Size())) {
        auto row = rows.GetObjectAt(static_cast<uint32_t>(i));
        in.Insert(L"fnId",
                  JsonValue::CreateStringValue(JsonString(s->report, L"fnId")));
        in.Insert(L"ip", JsonValue::CreateStringValue(JsonString(row, L"ip")));
        in.Insert(L"testedAt", JsonValue::CreateStringValue(
                                   JsonString(s->report, L"testedAt")));
        EntryRequest(s, L"prepare-entry-application", in, L"apply-preview");
      }
      return 0;
    }
    break;
  }
  case kEntryUpdate: {
    std::wstring kind, value, error;
    {
      std::lock_guard lock(s->mutex);
      kind.swap(s->pendingKind);
      value.swap(s->pendingValue);
      error.swap(s->pendingError);
    }
    if (kind.empty())
      return 0;
    const bool canceled = s->measuring && WaitForSingleObject(s->cancel, 0) == WAIT_OBJECT_0;
    if (kind == L"progress" && canceled) return 0;
    if (kind != L"progress")
      s->busy = false;
    if (s->loadingSnapshot && kind == L"load") {
      s->loadingSnapshot = false;
      if (!s->pendingMode.empty()) {
        auto mode = std::exchange(s->pendingMode, std::wstring{});
        EntryChangeMode(s, mode);
        return 0;
      }
      if (SendMessageW(s->mode, CB_GETDROPPEDSTATE, 0, 0)) return 0;
    }
    if (kind == L"mode-load" && !error.empty() && s->snapshot.Size()) {
      auto snapshot = s->snapshot;
      EntryRender(s, snapshot);
    }
    if (canceled) {
      kind = L"finished";
      error.clear();
      value.clear();
    }
    if (!error.empty() && kind == L"load") {
      if (!s->snapshot.Size()) {
        SetWindowTextW(GetDlgItem(window, 9210), error.c_str());
        EntryLayout(s);
      }
      return 0;
    }
    if (!error.empty()) {
      MessageBoxW(GetAncestor(window, GA_ROOT), error.c_str(), L("操作失败，请重试或查看诊断详情。"),
                  MB_OK | MB_ICONERROR);
      kind = L"finished";
    }
    auto result = value.empty() ? JsonObject{} : JsonObject::Parse(value);
    if (kind == L"load" || kind == L"mode-load") {
      if (kind == L"load" && !s->dirty && !s->suppressBackgroundProgress && s->snapshot.Stringify() == result.Stringify()) return 0;
      EntryRender(s, result);
    }
    else if (kind == L"address") {
      s->rendering = true;
      auto fixed =
          JsonString(result, L"fixed") + JsonString(result, L"separator");
      SetWindowTextW(GetDlgItem(window, 9212), fixed.c_str());
      EntryOptions(s->prefix, result.GetNamedArray(L"prefixes", JsonArray{}),
                   JsonString(result, L"prefix"));
      SetWindowTextW(s->address, L"");
      s->rendering = false;
    } else if (kind == L"measure-preview") {
      std::wstring text;
      for (auto item : result.GetNamedArray(L"messages", JsonArray{}))
        text += std::wstring(item.GetString()) + L"\n\n";
      s->busy = true;
      auto answer = MessageBoxW(GetAncestor(window, GA_ROOT), text.c_str(),
                               JsonString(result, L"title").c_str(),
                               MB_OKCANCEL | MB_ICONINFORMATION);
      s->busy = false;
      if (answer == IDOK)
        EntryStream(s, JsonString(result, L"action"),
                    JsonBool(result, L"review"));
    } else if (kind == L"edit-preview" || kind == L"apply-preview") {
      auto editor = result.GetNamedObject(L"editor", JsonObject{});
      auto failure = JsonString(editor, L"error");
      if (!failure.empty()) {
        MessageBoxW(GetAncestor(window, GA_ROOT), failure.c_str(), L("地址校验失败"),
                    MB_OK | MB_ICONWARNING);
        return 0;
      }
      if (!JsonBool(result, L"changed")) {
        auto title = JsonString(result, L"title");
        if (!title.empty())
          MessageBoxW(GetAncestor(window, GA_ROOT), title.c_str(), L("Cloudflare 入口配置"),
                      MB_OK | MB_ICONINFORMATION);
        EntryClearMeasurement(s);
        return 0;
      }
      if (JsonBool(result, L"confirm") &&
          MessageBoxW(GetAncestor(window, GA_ROOT),
                      L("当前使用 Cloudflare "
                        "时会立即重新连接，正在进行的访问可能中断。"),
                      L("应用入口设置？"), MB_OKCANCEL) != IDOK) {
        if (kind == L"apply-preview") EntryClearMeasurement(s);
        return 0;
      }
      auto request = result.GetNamedObject(L"request", JsonObject{});
      if (kind == L"edit-preview") {
        request.Insert(L"fnId", JsonValue::CreateStringValue(
                                    JsonString(s->snapshot, L"fnId")));
        request.Insert(L"manualAddress", JsonValue::CreateBooleanValue(true));
        request.Insert(L"settings",
                       result.GetNamedObject(L"settings").as<IJsonValue>());
        request.Insert(L"expectedSettings",
                       result.GetNamedObject(L"previous").as<IJsonValue>());
      }
      EntryRequest(s, L"set-cloudflare-entry", request, L"finished");
    } else if (kind == L"progress" || kind == L"review") {
      auto view = result.GetNamedObject(L"view", JsonObject{});
      EntryUpdateProgress(s, view);
      if (kind == L"review") {
        s->report = result;
        s->measuring = false;
        EnableWindow(s->action, TRUE);
        auto controls = s->snapshot.GetNamedObject(L"controls", JsonObject{});
        SetWindowTextW(s->action, L(JsonString(controls, L"action")).c_str());
        SendMessageW(s->results, LB_RESETCONTENT, 0, 0);
        int i = 0;
        for (auto item : view.GetNamedArray(L"rows", JsonArray{})) {
          auto row = item.GetObject();
          auto label = EntryMetric(row);
          SendMessageW(s->results, LB_ADDSTRING, 0,
                       reinterpret_cast<LPARAM>(label.c_str()));
          if (JsonBool(row, L"recommended"))
            SendMessageW(s->results, LB_SETCURSEL, i, 0);
          i++;
        }
      }
    } else {
      if (s->measuring) s->suppressBackgroundProgress = true;
      s->measuring = false;
      EnableWindow(s->action, TRUE);
      auto controls = s->snapshot.GetNamedObject(L"controls", JsonObject{});
      auto selection = controls.GetNamedObject(L"selection", JsonObject{});
      for (auto control : {s->family, s->prefix, s->address})
        EnableWindow(control, JsonBool(controls, L"editable"));
      EnableWindow(s->mode, JsonBool(selection, L"available"));
      SetWindowTextW(s->action, L(JsonString(controls, L"action")).c_str());
      EntryClearMeasurement(s);
      EntryRequest(s, L"cloudflare-entry", JsonObject{}, L"load");
    }
    EntryApplyAvailability(s);
    EntryLayout(s);
    return 0;
  }
  case WM_DESTROY: {
    SetEvent(s->cancel);
    KillTimer(window, 1);
    std::lock_guard lock(s->mutex);
    s->window = nullptr;
    delete holder;
    SetWindowLongPtrW(window, GWLP_USERDATA, 0);
    return 0;
  }
  }
  return DefWindowProcW(window, message, wParam, lParam);
}
HWND CreateEntrySettings(HWND parent) {
  WNDCLASSW wc{};
  wc.lpfnWndProc = EntryWindowProc;
  wc.hInstance = GetModuleHandleW(nullptr);
  wc.lpszClassName = L"FnCPNEntrySettings";
  wc.hCursor = LoadCursorW(nullptr, IDC_ARROW);
  wc.hbrBackground = GetSysColorBrush(COLOR_WINDOW);
  RegisterClassW(&wc);
  auto state = std::make_shared<EntryWindowState>();
  return CreateWindowExW(WS_EX_CONTROLPARENT, wc.lpszClassName, nullptr,
                         WS_CHILD | WS_CLIPCHILDREN | WS_CLIPSIBLINGS,
                         0, 0, 0, 0, parent, nullptr, wc.hInstance, &state);
}
