import { afterEach, describe, expect, it } from "vitest";

import { t } from "@/i18n";
import {
  APP_DOCUMENT_TITLE,
  formatDocumentTitle,
  resolveAdminDocumentTitle,
  resolveAdminHeaderTitle,
  resolveSettingsDocumentTitle,
  setActiveDocumentTitleLabel,
  setAppDocumentTitle,
} from "./documentTitle";

afterEach(() => {
  setActiveDocumentTitleLabel(null);
  setAppDocumentTitle("");
});

describe("formatDocumentTitle", () => {
  it("returns the app name when no label is provided", () => {
    expect(formatDocumentTitle()).toBe(APP_DOCUMENT_TITLE);
    expect(formatDocumentTitle("")).toBe(APP_DOCUMENT_TITLE);
    expect(formatDocumentTitle("   ")).toBe(APP_DOCUMENT_TITLE);
  });

  it("prefixes the current page label", () => {
    expect(formatDocumentTitle("Inception")).toBe("Inception · Prairie");
  });
});

describe("resolveSettingsDocumentTitle", () => {
  it("resolves nested settings route labels", () => {
    expect(resolveSettingsDocumentTitle("/settings/playback")).toBe("Playback Settings");
    expect(resolveSettingsDocumentTitle("/settings/home-screen")).toBe("Home Screen Settings");
  });

  it("titles the Prairie-only settings pages", () => {
    expect(resolveSettingsDocumentTitle("/settings/quick-connect")).toBe("Quick Connect Settings");
  });

  it("falls back to the base settings title", () => {
    expect(resolveSettingsDocumentTitle("/settings")).toBe("Settings");
    expect(resolveSettingsDocumentTitle("/settings/unknown")).toBe("Settings");
  });
});

describe("resolveAdminDocumentTitle", () => {
  it("resolves major admin sections", () => {
    expect(resolveAdminDocumentTitle("/admin")).toBe("Admin");
    expect(resolveAdminDocumentTitle("/admin/access-groups")).toBe("Admin Access Groups");
    expect(resolveAdminDocumentTitle("/admin/autoscan")).toBe("Admin Autoscan");
    expect(resolveAdminDocumentTitle("/admin/plugins")).toBe("Admin Plugins");
    expect(resolveAdminDocumentTitle("/admin/plugins/silo.mdblist")).toBe("Admin Plugin");
    expect(resolveAdminDocumentTitle("/admin/collections")).toBe("Admin Collections");
    expect(resolveAdminDocumentTitle("/admin/diagnostics")).toBe("Admin Client Diagnostics");
    expect(resolveAdminDocumentTitle("/admin/downloads")).toBe("Admin Downloads");
    expect(resolveAdminDocumentTitle("/admin/policy")).toBe("Admin Policy");
    expect(resolveAdminDocumentTitle("/admin/sections")).toBe("Admin Sections");
    expect(resolveAdminDocumentTitle("/admin/tasks/refresh-metadata")).toBe("Admin Task");
  });

  it("handles editor routes with clearer labels", () => {
    expect(resolveAdminDocumentTitle("/admin/collections/new")).toBe("New Admin Collection");
    expect(resolveAdminDocumentTitle("/admin/collections/col-7/edit")).toBe(
      "Edit Admin Collection",
    );
  });

  it("names a user's own page and the autoscan activity page apart from their lists", () => {
    expect(resolveAdminDocumentTitle("/admin/users")).toBe(t("web.admin.common.title.tab.users"));
    expect(resolveAdminDocumentTitle("/admin/users/7")).toBe(t("web.admin.common.title.tab.user"));
    expect(resolveAdminDocumentTitle("/admin/autoscan/activity")).toBe(
      t("web.admin.common.title.tab.autoscanActivity"),
    );
    expect(resolveAdminDocumentTitle("/admin/autoscan/other")).toBe("Admin Autoscan");
  });

  it("keeps the section title on a collection's own page", () => {
    expect(resolveAdminDocumentTitle("/admin/collections/col-7")).toBe("Admin Collections");
  });

  it("titles TV pages by their section", () => {
    expect(resolveAdminDocumentTitle("/admin/live/channels/12")).toBe(
      t("web.admin.tv.channels.title"),
    );
    expect(resolveAdminDocumentTitle("/admin/live/collections")).toBe(
      t("web.admin.tv.nav.collections"),
    );
    expect(resolveAdminDocumentTitle("/admin/live/sources")).toBe(t("web.admin.tv.setup.sources"));
    expect(resolveAdminDocumentTitle("/admin/live/guide-sources")).toBe(
      t("web.admin.tv.setup.sources"),
    );
  });

  it("falls back to the admin root for pages without a title", () => {
    expect(resolveAdminDocumentTitle("/admin/unknown")).toBe("Admin");
    expect(resolveAdminDocumentTitle("/admin/live")).toBe("Admin");
    expect(resolveAdminDocumentTitle("/admin/live/unknown")).toBe("Admin");
  });
});

describe("resolveAdminHeaderTitle", () => {
  it("uses the shorter header names", () => {
    expect(resolveAdminHeaderTitle("/admin")).toBe(
      t("web.admin.shell.mobileHeader.dashboardTitle"),
    );
    expect(resolveAdminHeaderTitle("/admin/users")).toBe(t("web.admin.common.title.header.users"));
    expect(resolveAdminHeaderTitle("/admin/users")).not.toBe(
      resolveAdminDocumentTitle("/admin/users"),
    );
  });

  it("names every TV page after the TV area", () => {
    expect(resolveAdminHeaderTitle("/admin/live/channels")).toBe(t("web.tv.title"));
    expect(resolveAdminHeaderTitle("/admin/live/sources")).toBe(t("web.tv.title"));
  });

  it("uses the tab title for the collection editor", () => {
    for (const path of ["/admin/collections/new", "/admin/collections/col-7/edit"]) {
      expect(resolveAdminHeaderTitle(path)).toBe(resolveAdminDocumentTitle(path));
    }
  });
});

describe("branding", () => {
  it("re-titles the open page when the server name arrives", () => {
    setActiveDocumentTitleLabel("Movies");
    setAppDocumentTitle("My Server");

    expect(APP_DOCUMENT_TITLE).toBe("My Server");
    expect(document.title).toBe("Movies · My Server");
    expect(formatDocumentTitle("Shows")).toBe("Shows · My Server");
  });

  it("shows only the server name once no page names itself", () => {
    setActiveDocumentTitleLabel("Movies");
    setActiveDocumentTitleLabel(undefined);
    setAppDocumentTitle("My Server");

    expect(document.title).toBe("My Server");
  });

  it("returns to the product name when branding is cleared", () => {
    setAppDocumentTitle("My Server");
    setAppDocumentTitle("");

    expect(APP_DOCUMENT_TITLE).toBe("Prairie");
    expect(document.title).toBe("Prairie");
  });
});
