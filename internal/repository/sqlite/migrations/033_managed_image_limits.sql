-- +goose Up
ALTER TABLE managed_image_blobs ADD COLUMN media_type TEXT NOT NULL DEFAULT '';

-- Keep positive support, not host-clamped ceilings. Existing queue holds are independent.
UPDATE managed_chats
SET controls = json_set(
    json_remove(controls, '$.Capabilities.ImageCounts', '$.Capabilities.ImageBytes'),
    '$.Capabilities.Images',
    json(CASE
        WHEN json_type(controls, '$.Capabilities.ImageCounts') = 'object' THEN coalesce(
            (
                SELECT json_group_object(entry.key, json('{"Supported":true}'))
                FROM json_each(controls, '$.Capabilities.ImageCounts') AS entry
                WHERE entry.type = 'integer' AND entry.value > 0
            ),
            '{}'
        )
        ELSE 'null'
    END),
    '$.EncodedOverflow', '',
    '$.EncodedOverflowModel', ''
)
WHERE json_valid(controls)
  AND (
    json_type(controls, '$.Capabilities.ImageCounts') IS NOT NULL
    OR json_type(controls, '$.Capabilities.ImageBytes') IS NOT NULL
    OR coalesce(json_extract(controls, '$.EncodedOverflow'), '') != ''
    OR coalesce(json_extract(controls, '$.EncodedOverflowModel'), '') != ''
  );
