import { useEffect, useState } from 'react';
import { nowInTimezone } from './windows';

/** Current weekday/minute/date in the time zone, refreshed every 30 s. */
export function useNowIn(timeZone: string): { day: number; minute: number; date: string } {
  const [now, setNow] = useState(() => nowInTimezone(new Date(), timeZone));
  useEffect(() => {
    setNow(nowInTimezone(new Date(), timeZone));
    const id = window.setInterval(() => setNow(nowInTimezone(new Date(), timeZone)), 30000);
    return () => clearInterval(id);
  }, [timeZone]);
  return now;
}
