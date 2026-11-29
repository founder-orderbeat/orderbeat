export interface GeofenceCheckResult {
  distanceM: number;
  allowed: boolean;
  reasonCode: "GEOFENCE_INSIDE_PERIMETER" | "GEOFENCE_OUTSIDE_PERIMETER";
}

export function distanceMeters(
  lat1: number,
  lng1: number,
  lat2: number,
  lng2: number
): number {
  const earthRadiusM = 6371000;
  const toRad = (deg: number) => (deg * Math.PI) / 180;
  const dLat = toRad(lat2 - lat1);
  const dLng = toRad(lng2 - lng1);
  const a =
    Math.sin(dLat / 2) * Math.sin(dLat / 2) +
    Math.cos(toRad(lat1)) *
      Math.cos(toRad(lat2)) *
      Math.sin(dLng / 2) *
      Math.sin(dLng / 2);
  const c = 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
  return Math.round(earthRadiusM * c);
}

export function checkPerimeter(
  repLat: number,
  repLng: number,
  shopLat: number,
  shopLng: number,
  radiusM = 150
): GeofenceCheckResult {
  const limit = radiusM > 0 ? radiusM : 150;
  const distanceM = distanceMeters(repLat, repLng, shopLat, shopLng);
  if (distanceM > limit) {
    return {
      distanceM,
      allowed: false,
      reasonCode: "GEOFENCE_OUTSIDE_PERIMETER",
    };
  }
  return {
    distanceM,
    allowed: true,
    reasonCode: "GEOFENCE_INSIDE_PERIMETER",
  };
}
