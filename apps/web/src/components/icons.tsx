/**
 * The app's icons: Hugeicons, Stroke Rounded (the free, MIT-licensed set).
 * Each one keeps the short name the components already use, so swapping a
 * glyph is a one-line change here.
 */
import {
  Add01Icon,
  UserCircleIcon,
  Bookmark02Icon,
  Alert02Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowDown02Icon,
  ArrowUp02Icon,
  Clock01Icon,
  PencilEdit02Icon,
  SquareIcon,
  CalculatorIcon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Coins01Icon,
  Copy01Icon,
  Delete02Icon,
  Download04Icon,
  FilterHorizontalIcon,
  FlashIcon,
  Globe02Icon,
  BulbIcon,
  Database01Icon,
  Link02Icon,
  ViewIcon,
  ViewOffIcon,
  HistoryIcon,
  Key01Icon,
  LinkSquare02Icon,
  Loading03Icon,
  MagicWand01Icon,
  Notification03Icon,
  PlayIcon,
  Refresh01Icon,
  RepeatIcon,
  Search01Icon,
  UserSearch01Icon,
  UserGroupIcon,
  Megaphone01Icon,
  SentIcon,
  Settings02Icon,
  SidebarLeft01Icon,
  SortingAZ01Icon,
  SortingZA01Icon,
  SparklesIcon,
  TableIcon,
  Sun03Icon,
  Moon02Icon,
  ComputerIcon,
  FileImportIcon,
  TextFontIcon,
  Tick02Icon,
  UnavailableIcon,
  Upload04Icon,
  WebhookIcon,
  SecurityCheckIcon,
} from "@hugeicons/core-free-icons";
import { HugeiconsIcon, type IconSvgElement } from "@hugeicons/react";

export interface IconProps {
  size?: number;
  className?: string;
  strokeWidth?: number;
  "aria-label"?: string;
  /** Hover text. Wraps the icon in a labelled span, since an svg's own <title> can't be passed through. */
  title?: string;
}

export type Icon = (props: IconProps) => React.JSX.Element;

/** Thin strokes read as "modern" but vanish at 12 px; 1.75 holds up at every size we use. */
const STROKE = 1.75;

function make(svg: IconSvgElement, name: string): Icon {
  const C = ({ size = 24, strokeWidth = STROKE, className, title, "aria-label": label }: IconProps) => {
    if (title)
      return (
        <span role="img" aria-label={label ?? title} title={title} className={className} style={{ display: "inline-flex", lineHeight: 0 }}>
          <HugeiconsIcon icon={svg} size={size} strokeWidth={strokeWidth} aria-hidden />
        </span>
      );
    return <HugeiconsIcon icon={svg} size={size} strokeWidth={strokeWidth} className={className} aria-label={label} aria-hidden={label ? undefined : true} />;
  };
  C.displayName = name;
  return C;
}

export const ArrowDown = make(ArrowDown02Icon, "ArrowDown");
export const ArrowDownAZ = make(SortingAZ01Icon, "ArrowDownAZ");
export const ArrowUp = make(ArrowUp02Icon, "ArrowUp");
export const ArrowUpZA = make(SortingZA01Icon, "ArrowUpZA");
export const Bell = make(Notification03Icon, "Bell");
export const Calculator = make(CalculatorIcon, "Calculator");
export const Clock = make(Clock01Icon, "Clock");
export const Check = make(Tick02Icon, "Check");
export const ChevronDown = make(ArrowDown01Icon, "ChevronDown");
export const CircleAlert = make(AlertCircleIcon, "CircleAlert");
export const CircleCheck = make(CheckmarkCircle02Icon, "CircleCheck");
export const CircleSlash = make(UnavailableIcon, "CircleSlash");
export const Coins = make(Coins01Icon, "Coins");
export const Copy = make(Copy01Icon, "Copy");
export const Bookmark = make(Bookmark02Icon, "Bookmark");
export const Database = make(Database01Icon, "Database");
export const LinkIcon = make(Link02Icon, "Link");
export const Eye = make(ViewIcon, "Eye");
export const EyeOff = make(ViewOffIcon, "EyeOff");
export const Download = make(Download04Icon, "Download");
export const ExternalLink = make(LinkSquare02Icon, "ExternalLink");
export const FileUp = make(FileImportIcon, "FileUp");
export const Filter = make(FilterHorizontalIcon, "Filter");
export const Globe = make(Globe02Icon, "Globe");
export const Lightbulb = make(BulbIcon, "Lightbulb");
export const History = make(HistoryIcon, "History");
export const ShieldCheck = make(SecurityCheckIcon, "ShieldCheck");
export const KeyRound = make(Key01Icon, "KeyRound");
export const Loader2 = make(Loading03Icon, "Loader2");
export const PanelLeft = make(SidebarLeft01Icon, "PanelLeft");
export const Monitor = make(ComputerIcon, "Monitor");
export const Moon = make(Moon02Icon, "Moon");
export const Pencil = make(PencilEdit02Icon, "Pencil");
export const Play = make(PlayIcon, "Play");
export const Plus = make(Add01Icon, "Plus");
export const RefreshCw = make(RepeatIcon, "RefreshCw");
export const RotateCw = make(Refresh01Icon, "RotateCw");
export const Search = make(Search01Icon, "Search");
export const Send = make(SentIcon, "Send");
export const Settings = make(Settings02Icon, "Settings");
export const Sparkles = make(SparklesIcon, "Sparkles");
export const Square = make(SquareIcon, "Square");
export const Sun = make(Sun03Icon, "Sun");
export const Table2 = make(TableIcon, "Table2");
export const Trash2 = make(Delete02Icon, "Trash2");
export const TriangleAlert = make(Alert02Icon, "TriangleAlert");
export const Type = make(TextFontIcon, "Type");
export const Upload = make(Upload04Icon, "Upload");
export const UserSearch = make(UserSearch01Icon, "UserSearch");
export const Users = make(UserGroupIcon, "Users");
export const CircleUser = make(UserCircleIcon, "CircleUser");
export const Megaphone = make(Megaphone01Icon, "Megaphone");
export const Wand2 = make(MagicWand01Icon, "Wand2");
export const Webhook = make(WebhookIcon, "Webhook");
export const X = make(Cancel01Icon, "X");
export const Zap = make(FlashIcon, "Zap");
