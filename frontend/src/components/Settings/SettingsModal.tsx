import React, { useId, useState } from "react";
import { ArrowDown, ArrowUp, Minus, Plus } from "lucide-react";
import { AlertSettings, useAlertSettings } from "../../hooks/useAlertSettings";
import { MAX_CONTRAST, useTheme } from "../../hooks/useTheme";
import { useQuickTools } from "../../hooks/useQuickTools";
import { useTableDensity } from "../../context/TableDensityContext";
import { useLogTypography, MIN_LOG_FONT_SIZE, MAX_LOG_FONT_SIZE } from "../../hooks/useLogTypography";
import { Modal } from "../Common/Modal";
import { TabPanel, Tabs } from "../Common/Tabs";
import { SegmentedFilter } from "../Common/ViewToolbar";

const TABS = [
  { value: "appearance", label: "Appearance" },
  { value: "quickTools", label: "Quick tools" },
  { value: "alerts", label: "Alerts" },
] as const;

type SettingsTab = (typeof TABS)[number]["value"];

const PREVIEW_LINES = [
  ["INFO", "text-slate-200", "Listening on :8080"],
  ["WARN", "text-amber-400", "Slow query: 142 ms"],
  ["ERROR", "text-rose-400", "Connection to redis:6379 timed out"],
];

const ALERT_EVENTS: [keyof AlertSettings, string, string][] = [
  ["onPodRestarted", "A pod restarts", "Its restart count goes up."],
  ["onPodRecreated", "A pod is replaced", "It is deleted and its controller starts a new one."],
  ["onPodFailed", "A pod fails", "It ends with an error, runs out of memory or keeps crashing."],
];

const ALERT_ACTIONS: [keyof AlertSettings, string, string][] = [
  ["actionNativeNotification", "Show a desktop notification", ""],
  ["actionFocusWindow", "Bring Kermitt to the front", "It also takes the keyboard focus from other apps."],
  ["actionSound", "Play a sound", "Only when a container whose logs are open goes away."],
];

const Section: React.FC<{ title: string; action?: React.ReactNode; children: React.ReactNode }> = ({
  title,
  action,
  children,
}) => {
  const id = useId();
  return (
    <section aria-labelledby={id} className="space-y-3">
      <div className="flex items-center justify-between min-h-[26px]">
        <h3 id={id} className="font-semibold text-slate-100">
          {title}
        </h3>
        {action}
      </div>
      {children}
    </section>
  );
};

/** A label on the left and its control on the right */
const Row: React.FC<{ label: string; htmlFor?: string; children: React.ReactNode }> = ({ label, htmlFor, children }) => (
  <div className="flex items-center justify-between gap-4 min-h-8">
    {htmlFor ? <label htmlFor={htmlFor}>{label}</label> : <span>{label}</span>}
    {children}
  </div>
);

export const SettingsModal: React.FC<{ onClose: () => void }> = ({ onClose }) => {
  const [activeTab, setActiveTab] = useState<SettingsTab>("appearance");

  return (
    <Modal
      title="Settings"
      onClose={onClose}
      className="h-[80vh] !max-w-xl"
      toolbar={
        <Tabs label="Settings" className="px-5" tabs={[...TABS]} value={activeTab} onChange={setActiveTab} />
      }
    >
      <TabPanel label={TABS.find((tab) => tab.value === activeTab)!.label} className="space-y-8">
        {activeTab === "appearance" ? <Appearance /> : activeTab === "quickTools" ? <QuickTools /> : <Alerts />}
      </TabPanel>
    </Modal>
  );
};

const Appearance: React.FC = () => {
  const { mode, setMode, preset, setPreset, presets, contrast, setContrast } = useTheme();
  const { density, setDensity } = useTableDensity();
  const { fontId, setFontId, fontFamily, fontSize, increaseFontSize, decreaseFontSize, resetTypography, availableFonts } =
    useLogTypography();
  const fontSelectId = useId();
  const contrastId = useId();

  return (
    <>
      <Section title="Theme">
        <Row label="Mode">
          <SegmentedFilter
            label="Mode"
            options={[
              { value: "dark", label: "Dark" },
              { value: "light", label: "Light" },
              { value: "system", label: "Same as system" },
            ]}
            value={mode}
            onChange={setMode}
          />
        </Row>
        <fieldset disabled={mode === "light"} className="disabled:opacity-50">
          <legend className="mb-1">
            Dark colours
            {mode === "light" && <span className="text-slate-400"> (not used in light mode)</span>}
          </legend>
          <div className="grid grid-cols-2 gap-x-4">
            {presets.map((p) => (
              <label key={p.id} className="flex items-center gap-2.5 h-8 cursor-pointer">
                <input
                  type="radio"
                  name="theme-preset"
                  checked={preset === p.id}
                  onChange={() => setPreset(p.id)}
                  className="w-4 h-4"
                />
                <span className="flex rounded overflow-hidden border border-slate-600" aria-hidden>
                  {[p.previewBg, p.previewCard, p.previewAccent].map((color) => (
                    <span key={color} className="w-4 h-4" style={{ backgroundColor: color }} />
                  ))}
                </span>
                {p.name}
              </label>
            ))}
          </div>
        </fieldset>
        <Row label="Extra contrast" htmlFor={contrastId}>
          <input
            id={contrastId}
            type="range"
            min={0}
            max={MAX_CONTRAST}
            step={5}
            value={contrast}
            onChange={(e) => setContrast(Number(e.target.value))}
            className="w-48"
          />
        </Row>
      </Section>

      <Section title="Tables">
        <Row label="Row height">
          <SegmentedFilter
            label="Row height"
            options={[
              { value: "comfortable", label: "Comfortable" },
              { value: "compact", label: "Compact" },
            ]}
            value={density}
            onChange={setDensity}
          />
        </Row>
      </Section>

      <Section
        title="Logs"
        action={
          <button type="button" onClick={resetTypography} className="btn btn-sm btn-quiet">
            Reset font
          </button>
        }
      >
        <Row label="Font" htmlFor={fontSelectId}>
          <select id={fontSelectId} value={fontId} onChange={(e) => setFontId(e.target.value)} className="field !w-48">
            {availableFonts.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </Row>
        <Row label="Text size">
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={decreaseFontSize}
              disabled={fontSize <= MIN_LOG_FONT_SIZE}
              aria-label="Smaller text"
              title="Smaller text"
              className="icon-btn"
            >
              <Minus />
            </button>
            <output className="w-12 text-center tabular-nums">{fontSize} px</output>
            <button
              type="button"
              onClick={increaseFontSize}
              disabled={fontSize >= MAX_LOG_FONT_SIZE}
              aria-label="Larger text"
              title="Larger text"
              className="icon-btn"
            >
              <Plus />
            </button>
          </div>
        </Row>
        <div
          role="img"
          aria-label="Example log lines in the chosen font"
          style={{ fontFamily, fontSize: `${fontSize}px`, lineHeight: 1.5 }}
          className="p-3 rounded-lg bg-terminal border border-slate-800 whitespace-pre overflow-hidden"
        >
          {PREVIEW_LINES.map(([level, color, text]) => (
            <div key={level} className={color}>
              {level.padEnd(6)}
              {text}
            </div>
          ))}
        </div>
      </Section>
    </>
  );
};

const QuickTools: React.FC = () => {
  const { allTools, enabledToolIds, enabledTools, toggleTool, moveTool, resetTools } = useQuickTools();
  // In the order of the buttons, so that moving one is seen here too
  const tools = [...enabledTools, ...allTools.filter((tool) => !enabledToolIds.includes(tool.id))];

  return (
    <Section
      title="Buttons on each pod"
      action={
        <button type="button" onClick={resetTools} className="btn btn-sm btn-quiet">
          Reset buttons
        </button>
      }
    >
      <ul className="divide-y divide-slate-800 border-y border-slate-800">
        {tools.map(({ id, label, description, icon: Icon }) => {
          const at = enabledToolIds.indexOf(id);
          const isEnabled = at !== -1;
          return (
            <li key={id} className="py-2 flex items-center gap-3">
              <label className="flex items-center gap-3 flex-1 min-w-0 cursor-pointer">
                <input
                  type="checkbox"
                  checked={isEnabled}
                  // One button always stays
                  disabled={isEnabled && enabledToolIds.length === 1}
                  onChange={() => toggleTool(id)}
                  className="w-4 h-4 flex-shrink-0"
                />
                <Icon className="w-4 h-4 flex-shrink-0 text-slate-400" aria-hidden />
                <span className="min-w-0">
                  <span className="block text-slate-100">{label}</span>
                  <span className="block text-slate-400">{description}</span>
                </span>
              </label>
              {isEnabled && (
                <div className="flex">
                  <button
                    type="button"
                    onClick={() => moveTool(id, "up")}
                    disabled={at === 0}
                    aria-label={`Move ${label} up`}
                    title="Move up"
                    className="icon-btn icon-btn-sm"
                  >
                    <ArrowUp />
                  </button>
                  <button
                    type="button"
                    onClick={() => moveTool(id, "down")}
                    disabled={at === enabledToolIds.length - 1}
                    aria-label={`Move ${label} down`}
                    title="Move down"
                    className="icon-btn icon-btn-sm"
                  >
                    <ArrowDown />
                  </button>
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </Section>
  );
};

const Alerts: React.FC = () => {
  const { settings, updateSettings, resetSettings, testAlert } = useAlertSettings();
  const [testSent, setTestSent] = useState(false);

  const checkbox = ([key, label, detail]: [keyof AlertSettings, string, string]) => (
    <label key={key} className="flex items-start gap-3 cursor-pointer">
      <input
        type="checkbox"
        checked={settings[key]}
        onChange={(e) => updateSettings({ [key]: e.target.checked })}
        className="w-4 h-4 mt-px flex-shrink-0"
      />
      <span>
        {label}
        {detail && <span className="block text-slate-400">{detail}</span>}
      </span>
    </label>
  );

  return (
    <>
      {checkbox(["enabled", "Alert me about pods", "Watches the pods of the chosen namespace while Kermitt runs."])}
      <fieldset disabled={!settings.enabled} className="space-y-8 disabled:opacity-50">
        <Section title="When">{ALERT_EVENTS.map(checkbox)}</Section>
        <Section title="What to do">{ALERT_ACTIONS.map(checkbox)}</Section>
      </fieldset>
      <div className="flex gap-2">
        <button
          type="button"
          onClick={async () => {
            await testAlert();
            setTestSent(true);
            setTimeout(() => setTestSent(false), 2500);
          }}
          className="btn"
        >
          {testSent ? "Test alert sent" : "Send a test alert"}
        </button>
        <button type="button" onClick={resetSettings} className="btn btn-quiet">
          Reset alerts
        </button>
      </div>
    </>
  );
};
