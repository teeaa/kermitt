import React, { useState } from "react";
import { Trash2 } from "lucide-react";
import { PIN_COLORS, PinnedItem, pinBackground } from "../../hooks/usePinnedItems";
import { Modal } from "../Common/Modal";

interface PinCustomizeModalProps {
  /** A pin that is not saved yet has no id */
  pin: PinnedItem;
  onClose: () => void;
  onSave: (id: string, updates: Partial<PinnedItem>) => void;
  onDelete: (id: string) => void;
}

const PRESET_EMOJIS = ["🚀", "🔐", "⚡", "📦", "🐞", "🛑", "🌐", "💾", "🛡️", "⚙️", "📊", "🔍", "🎯", "🔥"];

export const PinCustomizeModal: React.FC<PinCustomizeModalProps> = ({ pin, onClose, onSave, onDelete }) => {
  const [label, setLabel] = useState(pin.label);
  const [emoji, setEmoji] = useState(pin.emoji || "📦");
  const [color, setColor] = useState(pin.color || "emerald");
  const [podPattern, setPodPattern] = useState(pin.podPattern || "");

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    onSave(pin.id, {
      label: label.trim() || pin.label,
      emoji: emoji.trim() || "📦",
      color,
      podPattern: podPattern.trim(),
    });
    onClose();
  };

  return (
    <Modal
      title={pin.id ? "Edit pin" : "New pin"}
      subtitle={`${pin.namespace} in ${pin.context}`}
      size="sm"
      onClose={onClose}
      footer={
        <>
          {pin.id && (
            <button
              type="button"
              onClick={() => {
                onDelete(pin.id);
                onClose();
              }}
              className="btn btn-quiet mr-auto -ml-3"
            >
              <Trash2 />
              Delete pin
            </button>
          )}
          <button type="button" onClick={onClose} className="btn">
            Cancel
          </button>
          <button type="submit" form="pin-form" className="btn btn-primary">
            Save pin
          </button>
        </>
      }
    >
      <form id="pin-form" onSubmit={handleSave} className="space-y-4">
        <div className="space-y-1">
          <label htmlFor="pin-name" className="block font-medium">
            Name
          </label>
          <input
            id="pin-name"
            type="text"
            value={label}
            onChange={(e) => setLabel(e.target.value)}
            className="field"
            autoFocus
          />
        </div>

        <div className="space-y-1">
          <label htmlFor="pin-pattern" className="block font-medium">
            Pods to show
          </label>
          <input
            id="pin-pattern"
            type="text"
            value={podPattern}
            onChange={(e) => setPodPattern(e.target.value)}
            placeholder="redis-*"
            aria-describedby="pin-pattern-help"
            className="field font-mono"
          />
          <p id="pin-pattern-help" className="text-slate-400">
            The start of the pod names. Use * for all pods.
          </p>
        </div>

        <div className="space-y-1">
          <label htmlFor="pin-emoji" className="block font-medium">
            Emoji
          </label>
          <div className="flex items-start gap-2">
            <input
              id="pin-emoji"
              type="text"
              value={emoji}
              onChange={(e) => setEmoji(e.target.value)}
              maxLength={4}
              style={{ backgroundColor: pinBackground(color) }}
              className="field !w-12 text-center text-sm flex-shrink-0"
            />
            <div role="group" aria-label="Suggested emoji" className="flex flex-wrap gap-1">
              {PRESET_EMOJIS.map((preset) => (
                <button
                  key={preset}
                  type="button"
                  aria-pressed={emoji === preset}
                  onClick={() => setEmoji(preset)}
                  className="icon-btn text-sm aria-pressed:border-cyan-400"
                >
                  {preset}
                </button>
              ))}
            </div>
          </div>
        </div>

        <fieldset>
          <legend className="font-medium mb-1">Colour</legend>
          <div className="grid grid-cols-4 gap-1">
            {PIN_COLORS.map((option) => (
              <label key={option.id} className="flex items-center gap-2 h-8 cursor-pointer">
                <input
                  type="radio"
                  name="pin-color"
                  checked={color === option.id}
                  onChange={() => setColor(option.id)}
                  style={{ accentColor: option.hex }}
                  className="w-4 h-4"
                />
                <span className="w-3 h-3 rounded-full" style={{ backgroundColor: option.hex }} aria-hidden />
                {option.name}
              </label>
            ))}
          </div>
        </fieldset>
      </form>
    </Modal>
  );
};
