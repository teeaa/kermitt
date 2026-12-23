import { useState, useEffect } from "react";
import { ExternalLink } from "lucide-react";
import { BrowserOpenURL } from "../../../wailsjs/runtime/runtime";
import { GetAppVersion } from "../../../wailsjs/go/main/App";
import appIcon from "../../assets/images/appicon.png";
import { Modal } from "./Modal";

const GITHUB_REPO_URL = "https://github.com/teeaa/kermitt";

export function AboutModal({ onClose }: { onClose: () => void }) {
  const [version, setVersion] = useState("");

  useEffect(() => {
    GetAppVersion()
      .then((v) => setVersion(v || "dev"))
      .catch((err) => console.warn("[ABOUT] Could not fetch app version:", err));
  }, []);

  return (
    <Modal title="About Kermitt" size="sm" onClose={onClose} bodyClassName="p-6 text-center">
      <img src={appIcon} alt="" className="w-20 h-20 mx-auto mb-3 object-contain" />
      <p className="text-sm font-semibold text-slate-100">Kermitt</p>
      <p className="text-slate-400 mb-4">
        Kubernetes desktop app
        {version && `, version ${version.replace(/^v/, "")}`}
      </p>
      <a
        href={GITHUB_REPO_URL}
        onClick={(e) => {
          e.preventDefault();
          BrowserOpenURL(GITHUB_REPO_URL);
        }}
        className="inline-flex items-center gap-1.5 text-cyan-400 underline underline-offset-4"
      >
        Kermitt on GitHub
        <ExternalLink className="w-3.5 h-3.5" aria-hidden />
      </a>
    </Modal>
  );
}
