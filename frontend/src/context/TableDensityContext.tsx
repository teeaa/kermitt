import React, { createContext, useContext, useState } from "react";

export type TableDensity = "comfortable" | "compact";

export interface DensityClasses {
  rowHeight: string;
  cellPadding: string;
  headerPadding: string;
  textSize: string;
}

interface TableDensityContextValue {
  density: TableDensity;
  setDensity: (density: TableDensity) => void;
  densityClasses: DensityClasses;
}

const STORAGE_KEY = "kermitt_table_density";

const TableDensityContext = createContext<TableDensityContextValue | null>(null);

export const TableDensityProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [density, setDensityState] = useState<TableDensity>(() => {
    try {
      const saved = localStorage.getItem(STORAGE_KEY);
      if (saved === "compact" || saved === "comfortable") {
        return saved;
      }
    } catch {}
    return "comfortable";
  });

  const setDensity = (newDensity: TableDensity) => {
    setDensityState(newDensity);
    try {
      localStorage.setItem(STORAGE_KEY, newDensity);
    } catch {}
  };

  const densityClasses: DensityClasses =
    density === "compact"
      ? {
          rowHeight: "h-7",
          cellPadding: "px-2.5",
          headerPadding: "h-7 px-2.5",
          textSize: "text-[12px]",
        }
      : {
          rowHeight: "h-10",
          cellPadding: "px-4",
          headerPadding: "h-8 px-4",
          textSize: "text-xs",
        };

  return (
    <TableDensityContext.Provider value={{ density, setDensity, densityClasses }}>
      {children}
    </TableDensityContext.Provider>
  );
};

export const useTableDensity = (): TableDensityContextValue => {
  const ctx = useContext(TableDensityContext);
  if (!ctx) {
    return {
      density: "comfortable",
      setDensity: () => {},
      densityClasses: {
        rowHeight: "h-10",
        cellPadding: "px-4",
        headerPadding: "h-8 px-4",
        textSize: "text-xs",
      },
    };
  }
  return ctx;
};
