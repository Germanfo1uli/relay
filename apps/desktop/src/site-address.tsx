import { useId } from "react";
import { useQuery } from "@tanstack/react-query";
import { invoke } from "@tauri-apps/api/core";
import { Button, Field } from "./ui";
import type { Language } from "./api";

export type AddressCheck = { name: string; url: string; available: boolean };

export function suggestAddress(name: string) {
  const suggested = name.normalize("NFKD").toLowerCase().replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "").slice(0, 40).replace(/-+$/g, "");
  return suggested.length >= 3 ? suggested : "my-site";
}

export function useAddressCheck(value: string, gateway: string) {
  const valid = /^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$/.test(value);
  return useQuery({
    queryKey: ["site-address", gateway, value],
    queryFn: () => invoke<AddressCheck>("hosting_action", { input: { action: "address-check", address: value } }),
    enabled: valid,
    retry: false,
  });
}

export function legacyAddress(check: ReturnType<typeof useAddressCheck>) {
  return check.isError && String(check.error) === "hostingNotFound";
}

export function SiteAddress({ value, onChange, language, check, gateway, disabled, automatic, onAutomatic }: {
  value: string;
  onChange: (value: string) => void;
  language: Language;
  check: ReturnType<typeof useAddressCheck>;
  gateway: string;
  disabled: boolean;
  automatic?: boolean;
  onAutomatic?: (value: boolean) => void;
}) {
  const ru = language === "ru";
  const statusId = useId();
  const suggestions = [2, 3].map(number => `${value.slice(0, 38).replace(/-+$/g, "")}-${number}`);
  const checkedURL = check.data ? new URL(check.data.url) : null;
  const cloudSuffix = gateway.replace(/\/$/, "") === "https://relayhost.ru" ? ".relayhost.online" : "";
  const suffix = checkedURL?.host.startsWith(`${value}.`) ? checkedURL.host.slice(value.length) : cloudSuffix;
  const localLink = checkedURL?.protocol === "http:" && checkedURL.hostname.endsWith(".relay.localhost");
  const legacy = legacyAddress(check);
  const availability = check.data?.available
    ? ru ? "Адрес свободен" : "Address is available"
    : ru ? "Адрес занят или зарезервирован" : "Address is taken or reserved";
  return <div className="site-address">
    <Field label={automatic ? ru ? "Имя сайта" : "Site name" : ru ? "Адрес сайта" : "Site address"}>
      <span className="site-address-input">
        <input value={value} onChange={event => onChange(event.target.value.toLowerCase())}
          required minLength={3} maxLength={40} disabled={disabled}
          pattern="[a-z0-9][a-z0-9\\-]{1,38}[a-z0-9]" autoComplete="off" spellCheck={false} aria-describedby={statusId}/>
        {!automatic && suffix && <span>{suffix}</span>}
      </span>
    </Field>
    <p id={statusId} role="status">{check.isFetching
      ? ru ? "Проверяем адрес…" : "Checking address…"
      : automatic ? ru ? "Relay Cloud сгенерирует случайную ссылку." : "Relay Cloud will generate a random link."
      : legacy ? ru ? "Этот шлюз пока не поддерживает выбор адреса." : "This gateway does not support custom addresses yet."
      : check.isError ? String(check.error) === "invalidAddress"
        ? ru ? "Это имя зарезервировано или недопустимо." : "This name is reserved or invalid."
        : ru ? "Не удалось проверить адрес. Проверьте подключение к Relay Cloud." : "Could not check the address. Check the Relay Cloud connection."
        : check.data ? availability : ru ? "3–40 латинских букв, цифр или дефисов" : "3–40 Latin letters, digits, or hyphens"}</p>
    {localLink && <p className="dim">{ru ? "Тестовая ссылка откроется только на этом компьютере." : "This test link works only on this computer."}</p>}
    {onAutomatic && (automatic || legacy) && <label className="address-option">
      <input type="checkbox" checked={automatic ?? false} disabled={disabled}
        onChange={event => onAutomatic(event.target.checked)}/>
      {ru ? "Использовать случайный адрес" : "Use a random address"}
    </label>}
    {!automatic && check.data?.available === false && <div className="quick-actions">
      {suggestions.map(name => <Button disabled={disabled} key={name} onClick={() => onChange(name)}>{name}</Button>)}
    </div>}
  </div>;
}
