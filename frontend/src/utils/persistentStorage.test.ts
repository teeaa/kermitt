import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { kubeApi } from "../services/kubeApi";
import {
  SETTINGS_HYDRATED_EVENT,
  hydrateSettingsFromBackend,
  installPersistentStorageBridge,
} from "./persistentStorage";

vi.mock("../services/kubeApi", () => ({
  kubeApi: {
    getAppSettings: vi.fn(),
    patchAppPreferences: vi.fn(),
    deleteAppPreference: vi.fn(),
  },
}));

const api = vi.mocked(kubeApi);

function backendHas(preferences: Record<string, string>) {
  api.getAppSettings.mockResolvedValue({ contextNamespaces: {}, preferences } as any);
}

beforeEach(() => {
  vi.useFakeTimers();
  api.patchAppPreferences.mockReset().mockResolvedValue(undefined);
  api.deleteAppPreference.mockReset().mockResolvedValue(undefined);
  installPersistentStorageBridge();
});

afterEach(() => {
  vi.runAllTimers();
  vi.useRealTimers();
});

describe("mirroring localStorage to the backend", () => {
  it("batches quick writes and sends only the latest value of each key", () => {
    localStorage.setItem("kermitt:theme", "dark");
    localStorage.setItem("kermitt:theme", "light");
    localStorage.setItem("kermitt_cols_pods", "{}");
    expect(api.patchAppPreferences).not.toHaveBeenCalled();

    vi.advanceTimersByTime(150);

    expect(api.patchAppPreferences).toHaveBeenCalledExactlyOnceWith({
      "kermitt:theme": "light",
      kermitt_cols_pods: "{}",
    });
  });

  it("ignores keys that don't belong to the app", () => {
    localStorage.setItem("other", "1");
    localStorage.removeItem("other");
    vi.runAllTimers();
    expect(api.patchAppPreferences).not.toHaveBeenCalled();
    expect(api.deleteAppPreference).not.toHaveBeenCalled();
  });

  it("does not bring back a key that was removed before the batch was sent", () => {
    localStorage.setItem("kermitt:a", "1");
    localStorage.removeItem("kermitt:a");
    vi.runAllTimers();
    expect(api.patchAppPreferences).not.toHaveBeenCalled();
    expect(api.deleteAppPreference).toHaveBeenCalledWith("kermitt:a");
  });
});

describe("hydrateSettingsFromBackend", () => {
  it("restores app keys and announces it, without echoing them back", async () => {
    backendHas({ "kermitt:theme": "dark", unrelated: "x" });
    const onHydrated = vi.fn();
    window.addEventListener(SETTINGS_HYDRATED_EVENT, onHydrated, { once: true });

    await hydrateSettingsFromBackend();
    vi.runAllTimers();

    expect(localStorage.getItem("kermitt:theme")).toBe("dark");
    expect(localStorage.getItem("unrelated")).toBeNull();
    expect(onHydrated).toHaveBeenCalledOnce();
    expect(api.patchAppPreferences).not.toHaveBeenCalled();
  });

  it("copies existing local settings to an empty backend on first run", async () => {
    localStorage.setItem("kermitt:theme", "light");
    localStorage.setItem("other", "1");
    vi.runAllTimers();
    api.patchAppPreferences.mockClear();
    backendHas({});

    await hydrateSettingsFromBackend();

    expect(api.patchAppPreferences).toHaveBeenCalledExactlyOnceWith({ "kermitt:theme": "light" });
  });
});
