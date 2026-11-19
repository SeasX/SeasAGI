import { useState, type CSSProperties } from "react";
import { useTranslation } from "../i18n";

export interface MoneyInputOptions {
  /** Minimum value (inclusive) */
  min?: number;
  /** Maximum value (inclusive) */
  max?: number;
  /** Allowed number of decimal places */
  precision?: number;
  /** Whether the value must be an integer */
  integer?: boolean;
  /** Whether an empty string is considered valid (optional field) */
  allowEmpty?: boolean;
}

/**
 * Parses a money/quota input: rejects NaN, Infinity, negatives, out-of-range values, and excessive precision.
 * Returns null when invalid (an empty string also returns null when allowEmpty is set).
 */
export function parseMoneyInput(raw: string, options: MoneyInputOptions = {}): number | null {
  const text = raw.trim();
  if (text === "") return null;
  // Accept only plain decimal numbers, avoiding implicit conversions such as Number("0x10") and Number("1e3").
  if (!/^\d+(\.\d+)?$/.test(text)) return null;
  const value = Number(text);
  if (!Number.isFinite(value)) return null;
  if (value < 0) return null;
  if (options.integer && !Number.isInteger(value)) return null;
  if (options.min !== undefined && value < options.min) return null;
  if (options.max !== undefined && value > options.max) return null;
  if (!options.integer && options.precision !== undefined) {
    const decimals = text.includes(".") ? text.split(".")[1].length : 0;
    if (decimals > options.precision) return null;
  }
  return value;
}

interface MoneyInputProps extends MoneyInputOptions {
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  required?: boolean;
  disabled?: boolean;
  style?: CSSProperties;
  className?: string;
}

/**
 * Money/quota input field: validates finiteness, non-negativity, precision, and bounds as you type,
 * preventing Infinity/NaN from being serialized to null by JSON and submitted to the backend.
 */
export function MoneyInput({
  value,
  onChange,
  min,
  max,
  precision = 2,
  integer = false,
  allowEmpty = false,
  placeholder,
  required = false,
  disabled = false,
  style,
  className = "form-input",
}: MoneyInputProps) {
  const { t } = useTranslation();
  const [error, setError] = useState<string | null>(null);

  const validate = (text: string): string | null => {
    if (!text.trim()) return required ? t("money.required") : null;
    if (!/^\d+(\.\d+)?$/.test(text.trim())) return t("money.invalid");
    const num = Number(text);
    if (!Number.isFinite(num)) return t("money.invalid");
    if (num < 0) return t("money.nonNegative");
    if (min !== undefined && num < min) return t("money.min", { min });
    if (max !== undefined && num > max) return t("money.max", { max });
    if (integer && !Number.isInteger(num)) return t("money.integer");
    if (!integer && !allowEmpty) {
      const decimals = text.includes(".") ? text.split(".")[1].length : 0;
      if (decimals > precision) return t("money.precision", { precision });
    }
    return null;
  };

  return (
    <div>
      <input
        className={className}
        type="text"
        inputMode={integer ? "numeric" : "decimal"}
        value={value}
        onChange={(e) => {
          const next = e.target.value;
          onChange(next);
          setError(validate(next));
        }}
        placeholder={placeholder}
        required={required}
        disabled={disabled}
        aria-invalid={!!error}
        style={style}
      />
      {error && (
        <span className="form-hint" style={{ color: "var(--danger, #ef4444)", display: "block", marginTop: 4 }}>
          {error}
        </span>
      )}
    </div>
  );
}
