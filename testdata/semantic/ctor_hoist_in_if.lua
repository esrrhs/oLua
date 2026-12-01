local function f()
    local sum=0
    for i=1,10 do
        if i>0 then
            local record={x=2,y=3}
            sum=sum+record.x+record.y
        end
    end
    return sum
end
return f()
